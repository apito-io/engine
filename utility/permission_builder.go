package utility

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/apito-io/engine/models"
)

type CRUDPermissions struct {
	Create bool
	Read   bool
	Update bool
	Delete bool
}

func noneAPIPermission() *models.APIPermission {
	return &models.APIPermission{
		Read:   "none",
		Create: "none",
		Update: "none",
		Delete: "none",
	}
}

func allAPIPermission() *models.APIPermission {
	return &models.APIPermission{
		Read:   "all",
		Create: "all",
		Update: "all",
		Delete: "all",
	}
}

// LookupAPIPermission returns role permissions for a model id (canonical snake, legacy camel, or "*" wildcard).
func LookupAPIPermission(role *models.Role, modelName string) (*models.APIPermission, bool) {
	if role == nil || role.APIPermissions == nil {
		return nil, false
	}
	if ap, ok := role.APIPermissions[modelName]; ok && ap != nil {
		return ap, true
	}
	if ap, ok := role.APIPermissions[CamelFromAny(modelName)]; ok && ap != nil {
		return ap, true
	}
	if modelName != "*" {
		if ap, ok := role.APIPermissions["*"]; ok && ap != nil {
			return ap, true
		}
	}
	return nil, false
}

// MoveAPIPermissionKey renames a permission map entry from oldName to newName.
// If newName already exists, the old key is dropped so the newer grant wins.
func MoveAPIPermissionKey(perms map[string]*models.APIPermission, oldName, newName string) {
	if perms == nil {
		return
	}
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" || newName == "" || oldName == newName {
		return
	}
	srcKey := oldName
	old, ok := perms[oldName]
	if !ok {
		camel := CamelFromAny(oldName)
		if camel != oldName {
			if ap, found := perms[camel]; found {
				old, ok, srcKey = ap, true, camel
			}
		}
	}
	if !ok || old == nil {
		return
	}
	if _, exists := perms[newName]; !exists {
		perms[newName] = old
	}
	if srcKey != newName {
		delete(perms, srcKey)
	}
}

// RewriteProjectPermissionKeys updates role and plan API permission keys after a model rename.
// Public GraphQL hides relation fields (e.g. variant_list) when the staff role still grants
// the old model id (tag) and the schema now uses the new id (variant).
func RewriteProjectPermissionKeys(project *models.Project, oldName, newName string) {
	if project == nil {
		return
	}
	for _, role := range project.Roles {
		if role != nil {
			MoveAPIPermissionKey(role.APIPermissions, oldName, newName)
		}
	}
	for _, plan := range project.Plans {
		if plan != nil {
			MoveAPIPermissionKey(plan.APIPermissions, oldName, newName)
		}
	}
}

// RoleBypassesDataACL is true for project admin (IsAdmin or id admin/owner),
// unless a tenant plan ceiling has been applied (PlanClamped).
func RoleBypassesDataACL(role *models.Role) bool {
	if role == nil || role.PlanClamped {
		return false
	}
	if role.IsAdmin {
		return true
	}
	id := strings.ToLower(strings.TrimSpace(role.ID))
	return id == "admin" || id == "owner"
}

// EffectivePermission returns the resolved APIPermission for a model.
//   - Admin bypass → all/all/all/all
//   - demo system role (id=="demo" && SystemGenerated) → read all, mutations none
//   - team system role → use LookupAPIPermission or none defaults (NOT blanket all)
//   - Do NOT treat SystemGenerated alone as all CRUD
//   - Missing model → all none
func EffectivePermission(role *models.Role, modelName string) *models.APIPermission {
	if role == nil {
		return noneAPIPermission()
	}
	if role.ReadOnlyProject {
		return &models.APIPermission{
			Read:   "all",
			Create: "none",
			Update: "none",
			Delete: "none",
		}
	}
	if RoleBypassesDataACL(role) {
		return allAPIPermission()
	}
	if role.ID == "demo" && role.SystemGenerated {
		return &models.APIPermission{
			Read:   "all",
			Create: "none",
			Update: "none",
			Delete: "none",
		}
	}
	if ap, ok := LookupAPIPermission(role, modelName); ok && ap != nil {
		return ap
	}
	return noneAPIPermission()
}

// BuildCRUDPermissions is a thin wrapper around EffectivePermission for backward compatibility.
func BuildCRUDPermissions(modelName string, role *models.Role) (*models.APIPermission, error) {
	if role == nil {
		return nil, errors.New("Role Cant be Nil")
	}
	return EffectivePermission(role, modelName), nil
}

func ValidatePermissions(vv map[string]interface{}) (*models.APIPermission, error) {
	var p = &models.APIPermission{}
	if val, ok := ValidateReadScope(vv["read"]); ok && val != nil {
		p.Read = *val
	} else {
		return nil, errors.New("invalid Read Permissions")
	}
	if val, ok := ValidateCreateScope(vv["create"]); ok && val != nil {
		p.Create = *val
	} else {
		return nil, errors.New("invalid Create Permissions")
	}
	if val, ok := ValidateUpdateScope(vv["update"]); ok && val != nil {
		p.Update = *val
	} else {
		return nil, errors.New("invalid Update Permissions")
	}
	if val, ok := ValidateDeleteScope(vv["delete"]); ok && val != nil {
		p.Delete = *val
	} else {
		return nil, errors.New("invalid Delete Permissions")
	}
	return p, nil
}

// NormalizeLegacyScope maps retired scope values for migration of stored roles.
// custom_logic → none. Other values are returned unchanged (trimmed).
func NormalizeLegacyScope(s string) string {
	s = strings.TrimSpace(s)
	if s == "custom_logic" {
		return "none"
	}
	return s
}

func validateScopeIn(p interface{}, allowed map[string]struct{}) (*string, bool) {
	if p == nil {
		none := "none"
		return &none, true
	}
	s, ok := p.(string)
	if !ok || s == "" {
		return nil, false
	}
	s = strings.TrimSpace(s)
	// Reject retired scopes at validation time; use NormalizeLegacyScope for stored-role migration.
	if s == "custom_logic" {
		return nil, false
	}
	if _, ok := allowed[s]; !ok {
		return nil, false
	}
	out := s
	return &out, true
}

var (
	readScopes = map[string]struct{}{
		"none": {}, "all": {}, "auth": {}, "own": {},
	}
	createScopes = map[string]struct{}{
		"none": {}, "all": {}, "auth": {},
	}
	updateDeleteScopes = map[string]struct{}{
		"none": {}, "all": {}, "auth": {}, "own": {},
	}
)

// ValidateReadScope accepts none | all | auth | own.
func ValidateReadScope(p interface{}) (*string, bool) {
	return validateScopeIn(p, readScopes)
}

// ValidateCreateScope accepts none | all | auth (rejects own and custom_logic).
func ValidateCreateScope(p interface{}) (*string, bool) {
	return validateScopeIn(p, createScopes)
}

// ValidateUpdateScope accepts none | all | auth | own.
func ValidateUpdateScope(p interface{}) (*string, bool) {
	return validateScopeIn(p, updateDeleteScopes)
}

// ValidateDeleteScope accepts none | all | auth | own.
func ValidateDeleteScope(p interface{}) (*string, bool) {
	return validateScopeIn(p, updateDeleteScopes)
}

// ValidateScope accepts permission scope strings for read/update/delete-compatible sets.
// Prefer operation-aware validators. custom_logic is rejected.
func ValidateScope(p interface{}) (*string, bool) {
	return ValidateReadScope(p)
}

// MigrateAPIPermissionScopes maps custom_logic → none on each field. Returns whether any field changed.
func MigrateAPIPermissionScopes(ap *models.APIPermission) (changed bool) {
	if ap == nil {
		return false
	}
	if ap.Read == "custom_logic" {
		ap.Read = "none"
		changed = true
	}
	if ap.Create == "custom_logic" {
		ap.Create = "none"
		changed = true
	}
	if ap.Update == "custom_logic" {
		ap.Update = "none"
		changed = true
	}
	if ap.Delete == "custom_logic" {
		ap.Delete = "none"
		changed = true
	}
	return changed
}

// MigrateRoleAPIPermissions migrates custom_logic scopes on all model permissions.
// Returns the count of fields migrated.
func MigrateRoleAPIPermissions(role *models.Role) int {
	if role == nil || role.APIPermissions == nil {
		return 0
	}
	count := 0
	for _, ap := range role.APIPermissions {
		if ap == nil {
			continue
		}
		before := *ap
		if MigrateAPIPermissionScopes(ap) {
			if before.Read != ap.Read {
				count++
			}
			if before.Create != ap.Create {
				count++
			}
			if before.Update != ap.Update {
				count++
			}
			if before.Delete != ap.Delete {
				count++
			}
		}
	}
	return count
}

// CloneRole deep-copies a role for duplication. Copied roles are never admin or system-generated.
func CloneRole(src *models.Role) *models.Role {
	if src == nil {
		return &models.Role{}
	}
	dst := &models.Role{
		SystemGenerated: false,
		IsAdmin:         false,
		IsProjectUser:   src.IsProjectUser,
		ReadOnlyProject: src.ReadOnlyProject,
	}
	if len(src.LogicExecutions) > 0 {
		dst.LogicExecutions = append([]string(nil), src.LogicExecutions...)
	}
	if len(src.AdministrativePermissions) > 0 {
		dst.AdministrativePermissions = append([]string(nil), src.AdministrativePermissions...)
	}
	if src.APIPermissions != nil {
		dst.APIPermissions = make(map[string]*models.APIPermission, len(src.APIPermissions))
		for k, v := range src.APIPermissions {
			if v == nil {
				continue
			}
			cp := *v
			dst.APIPermissions[k] = &cp
		}
	}
	return dst
}

// PermissionOp identifies a CRUD operation for scope ranking / min.
type PermissionOp string

const (
	OpRead   PermissionOp = "read"
	OpCreate PermissionOp = "create"
	OpUpdate PermissionOp = "update"
	OpDelete PermissionOp = "delete"
)

// ScopeRank returns the ordinal of a scope for the given operation.
// Lattice: none < own < auth < all. Create has no own (own ranks as none).
func ScopeRank(op PermissionOp, scope string) int {
	s := strings.TrimSpace(strings.ToLower(scope))
	if s == "" || s == "none" || s == "custom_logic" {
		return 0
	}
	if op == OpCreate && s == "own" {
		return 0
	}
	switch s {
	case "own":
		return 1
	case "auth":
		return 2
	case "all":
		return 3
	default:
		return 0
	}
}

// MinScope returns the more restrictive of a and b for the given operation.
func MinScope(op PermissionOp, a, b string) string {
	ra, rb := ScopeRank(op, a), ScopeRank(op, b)
	if ra <= rb {
		return normalizeScopeForOp(op, a)
	}
	return normalizeScopeForOp(op, b)
}

func normalizeScopeForOp(op PermissionOp, scope string) string {
	s := strings.TrimSpace(strings.ToLower(scope))
	if s == "" || s == "custom_logic" {
		return "none"
	}
	if op == OpCreate && s == "own" {
		return "none"
	}
	switch s {
	case "none", "own", "auth", "all":
		return s
	default:
		return "none"
	}
}

// LookupPlanAPIPermission returns plan permissions for a model, falling back to "*" wildcard.
func LookupPlanAPIPermission(plan *models.Plan, modelName string) (*models.APIPermission, bool) {
	if plan == nil || plan.APIPermissions == nil {
		return nil, false
	}
	if ap, ok := plan.APIPermissions[modelName]; ok && ap != nil {
		return ap, true
	}
	if ap, ok := plan.APIPermissions[CamelFromAny(modelName)]; ok && ap != nil {
		return ap, true
	}
	if ap, ok := plan.APIPermissions["*"]; ok && ap != nil {
		return ap, true
	}
	if ap, ok := plan.APIPermissions[`"*"`]; ok && ap != nil {
		return ap, true
	}
	return nil, false
}

// PlanAllowsLogic reports whether a plan permits a logic/function execution.
// Empty LogicExecutions or "*" entry means fully permissive.
func PlanAllowsLogic(plan *models.Plan, fn string) bool {
	if plan == nil {
		return true
	}
	if len(plan.LogicExecutions) == 0 {
		return true
	}
	fn = strings.TrimSpace(fn)
	for _, e := range plan.LogicExecutions {
		e = strings.TrimSpace(e)
		if e == "*" || (fn != "" && e == fn) {
			return true
		}
	}
	return false
}

// IntersectLogicExecutions returns the intersection of role and plan logic lists.
// A nil/empty plan list or "*" means the role list is unchanged (fully permissive plan).
func IntersectLogicExecutions(roleLogic, planLogic []string) []string {
	if len(planLogic) == 0 {
		return append([]string(nil), roleLogic...)
	}
	planAllowsAll := false
	planSet := make(map[string]struct{}, len(planLogic))
	for _, e := range planLogic {
		e = strings.TrimSpace(e)
		if e == "*" {
			planAllowsAll = true
			break
		}
		if e != "" {
			planSet[e] = struct{}{}
		}
	}
	if planAllowsAll {
		return append([]string(nil), roleLogic...)
	}
	if len(roleLogic) == 0 {
		return nil
	}
	out := make([]string, 0, len(roleLogic))
	for _, e := range roleLogic {
		e = strings.TrimSpace(e)
		if e == "*" {
			// Role allows all; result is the plan allowlist.
			for p := range planSet {
				out = append(out, p)
			}
			return out
		}
		if _, ok := planSet[e]; ok {
			out = append(out, e)
		}
	}
	return out
}

// IntersectAPIPermission applies the plan ceiling with read-only grace:
//
//	create/update/delete = min(role, plan) always
//	read = min(role, plan) when plan.read != none; otherwise falls back to role.read
//
// Returns the intersected permission and whether read grace applied.
func IntersectAPIPermission(roleAP, planAP *models.APIPermission) (out *models.APIPermission, readGrace bool) {
	roleAP = coalesceAP(roleAP)
	planAP = coalesceAP(planAP)
	out = &models.APIPermission{
		Create: MinScope(OpCreate, roleAP.Create, planAP.Create),
		Update: MinScope(OpUpdate, roleAP.Update, planAP.Update),
		Delete: MinScope(OpDelete, roleAP.Delete, planAP.Delete),
	}
	planRead := normalizeScopeForOp(OpRead, planAP.Read)
	if planRead == "none" {
		out.Read = normalizeScopeForOp(OpRead, roleAP.Read)
		readGrace = ScopeRank(OpRead, roleAP.Read) > 0
	} else {
		out.Read = MinScope(OpRead, roleAP.Read, planAP.Read)
	}
	return out, readGrace
}

func coalesceAP(ap *models.APIPermission) *models.APIPermission {
	if ap == nil {
		return noneAPIPermission()
	}
	return ap
}

// IntersectRoleWithPlan clones the role and clamps it under the plan ceiling.
// Clears IsAdmin so RoleBypassesDataACL no longer wins for tenant app users.
// Nil plan returns a clone without clamping (permissive).
// Plan with empty api_permissions is treated as fully permissive (seeded "*" style).
// Optional projectModels expands wildcard/admin roles across all project models so
// public schema building and myEffectivePermissions retain explicit per-model scopes
// even when the plan only specifies "*".
func IntersectRoleWithPlan(role *models.Role, plan *models.Plan, projectModels ...string) *models.Role {
	if role == nil {
		return nil
	}
	if plan == nil {
		return CloneRoleKeepingIdentity(role)
	}
	roleBypasses := RoleBypassesDataACL(role)
	var roleWildcardAP *models.APIPermission
	if roleBypasses {
		roleWildcardAP = allAPIPermission()
	} else if role.APIPermissions != nil {
		if ap, ok := role.APIPermissions["*"]; ok && ap != nil {
			roleWildcardAP = ap
		}
	}

	out := CloneRoleKeepingIdentity(role)
	// Plan present → clamp admin bypass so tenant admins cannot escape the ceiling.
	out.IsAdmin = false
	out.PlanClamped = true

	roleLogic := role.LogicExecutions
	if roleBypasses && len(roleLogic) == 0 {
		roleLogic = []string{"*"}
	}
	out.LogicExecutions = IntersectLogicExecutions(roleLogic, plan.LogicExecutions)

	// Build model key union from role + plan (and projectModels for wildcard/admin roles).
	modelsSet := make(map[string]struct{})
	if role.APIPermissions != nil {
		for k := range role.APIPermissions {
			if k != "*" {
				modelsSet[k] = struct{}{}
			}
		}
	}
	if plan.APIPermissions != nil {
		for k := range plan.APIPermissions {
			if k != "*" {
				modelsSet[k] = struct{}{}
			}
		}
	}
	if roleWildcardAP != nil {
		for _, m := range projectModels {
			m = strings.TrimSpace(m)
			if m != "" && m != "*" {
				modelsSet[m] = struct{}{}
			}
		}
	}

	out.APIPermissions = make(map[string]*models.APIPermission, len(modelsSet)+1)
	for modelName := range modelsSet {
		// Tenant admin has empty APIPermissions (ACL bypass). After IsAdmin is
		// cleared, missing keys would become none∩plan=none and drop every
		// model from the public GraphQL schema. Treat pre-clamp admin as full
		// role CRUD so the plan remains a ceiling, not a wipe.
		var roleAP *models.APIPermission
		if roleBypasses {
			roleAP = allAPIPermission()
		} else {
			roleAP, _ = LookupAPIPermission(role, modelName)
			if roleAP == nil {
				roleAP = noneAPIPermission()
			}
		}
		planAP, ok := LookupPlanAPIPermission(plan, modelName)
		if !ok || planAP == nil {
			// No plan entry and no wildcard → fully permissive plan for this model.
			planAP = allAPIPermission()
		}
		intersected, _ := IntersectAPIPermission(roleAP, planAP)
		out.APIPermissions[modelName] = intersected
	}
	if roleWildcardAP != nil {
		planWildcard, ok := LookupPlanAPIPermission(plan, "*")
		if !ok || planWildcard == nil {
			planWildcard = allAPIPermission()
		}
		outWildcard, _ := IntersectAPIPermission(roleWildcardAP, planWildcard)
		out.APIPermissions["*"] = outWildcard
	}
	return out
}

// CloneRoleKeepingIdentity deep-copies a role including ID / admin / system flags.
func CloneRoleKeepingIdentity(src *models.Role) *models.Role {
	if src == nil {
		return &models.Role{}
	}
	dst := &models.Role{
		ID:              src.ID,
		SystemGenerated: src.SystemGenerated,
		IsAdmin:         src.IsAdmin,
		IsProjectUser:   src.IsProjectUser,
		ReadOnlyProject: src.ReadOnlyProject,
	}
	if len(src.LogicExecutions) > 0 {
		dst.LogicExecutions = append([]string(nil), src.LogicExecutions...)
	}
	if len(src.AdministrativePermissions) > 0 {
		dst.AdministrativePermissions = append([]string(nil), src.AdministrativePermissions...)
	}
	if src.APIPermissions != nil {
		dst.APIPermissions = make(map[string]*models.APIPermission, len(src.APIPermissions))
		for k, v := range src.APIPermissions {
			if v == nil {
				continue
			}
			cp := *v
			dst.APIPermissions[k] = &cp
		}
	}
	return dst
}

// ErrQuotaExceeded is returned when a create would exceed a plan quota.
const ErrQuotaExceeded = "plan quota exceeded"

// QuotaKeyAppUsers is the quotas map key for max app users in a tenant.
const QuotaKeyAppUsers = "max_app_users"

// QuotaKeyStorageMB is the quotas map key for storage limit in megabytes.
const QuotaKeyStorageMB = "storage_mb"

// QuotaKeyRecordsPrefix prefixes per-model record limits: max_records.<model>.
const QuotaKeyRecordsPrefix = "max_records."

// QuotaWindow is how a stored quota value is enforced.
type QuotaWindow int

const (
	// QuotaWindowUnlimited is empty, 0, or -1. The create check does not count rows.
	QuotaWindowUnlimited QuotaWindow = iota
	// QuotaWindowLifetime counts rows that exist now.
	QuotaWindowLifetime
	// QuotaWindowMonthly counts rows created in the current Asia/Dhaka calendar month.
	QuotaWindowMonthly
)

// ParsedQuota is a quota value after validation.
type ParsedQuota struct {
	Window QuotaWindow
	Limit  int
}

// Dhaka is UTC+6 with no daylight-saving shift.
var dhaka = time.FixedZone("Asia/Dhaka", 6*60*60)

// DhakaMonthBounds returns the current Asia/Dhaka month as [from, until) dates, YYYY-MM-DD.
func DhakaMonthBounds(now time.Time) (from, until string) {
	t := now.In(dhaka)
	start := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, dhaka)
	next := start.AddDate(0, 1, 0)
	return start.Format("2006-01-02"), next.Format("2006-01-02")
}

// ParseQuotaValue reads one quota. allowMonthly is true only for max_records.* keys.
func ParseQuotaValue(raw string, allowMonthly bool) (ParsedQuota, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0" || s == "-1" {
		return ParsedQuota{Window: QuotaWindowUnlimited}, nil
	}
	if s[0] == 'M' || s[0] == 'm' {
		if !allowMonthly {
			return ParsedQuota{}, fmt.Errorf("monthly quota is only valid for max_records")
		}
		n, err := strconv.Atoi(strings.TrimSpace(s[1:]))
		if err != nil || n <= 0 {
			return ParsedQuota{}, fmt.Errorf("invalid quota %q", raw)
		}
		return ParsedQuota{Window: QuotaWindowMonthly, Limit: n}, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return ParsedQuota{}, fmt.Errorf("invalid quota %q", raw)
	}
	if n == 0 {
		return ParsedQuota{Window: QuotaWindowUnlimited}, nil
	}
	return ParsedQuota{Window: QuotaWindowLifetime, Limit: n}, nil
}

// ParsePlanQuota reads plan.Quotas[key]. A missing key is unlimited.
func ParsePlanQuota(plan *models.Plan, key string) (ParsedQuota, error) {
	if plan == nil || plan.Quotas == nil {
		return ParsedQuota{Window: QuotaWindowUnlimited}, nil
	}
	raw, ok := plan.Quotas[key]
	if !ok {
		if quoted, qok := plan.Quotas[`"`+key+`"`]; qok {
			raw, ok = quoted, true
		}
	}
	if !ok {
		return ParsedQuota{Window: QuotaWindowUnlimited}, nil
	}
	return ParseQuotaValue(string(raw), strings.HasPrefix(key, QuotaKeyRecordsPrefix))
}

// CanonicalQuota validates raw and returns the stored form: "0", "-1", "1000", or "M1000".
func CanonicalQuota(raw string, allowMonthly bool) (models.QuotaValue, error) {
	parsed, err := ParseQuotaValue(raw, allowMonthly)
	if err != nil {
		return "", err
	}
	switch parsed.Window {
	case QuotaWindowMonthly:
		return models.QuotaValue("M" + strconv.Itoa(parsed.Limit)), nil
	case QuotaWindowLifetime:
		return models.QuotaValue(strconv.Itoa(parsed.Limit)), nil
	default:
		if strings.TrimSpace(raw) == "0" {
			return "0", nil
		}
		if strings.TrimSpace(raw) == "" {
			return "0", nil
		}
		return "-1", nil
	}
}

// QuotaFromArg accepts a GraphQL JSON number or string.
func QuotaFromArg(v interface{}, allowMonthly bool) (models.QuotaValue, error) {
	switch n := v.(type) {
	case string:
		return CanonicalQuota(n, allowMonthly)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return CanonicalQuota(strconv.FormatInt(i, 10), allowMonthly)
		}
		f, err := n.Float64()
		if err != nil {
			return "", fmt.Errorf("invalid quota value")
		}
		return CanonicalQuota(strconv.FormatInt(int64(f), 10), allowMonthly)
	case float64:
		return CanonicalQuota(strconv.FormatInt(int64(n), 10), allowMonthly)
	case float32:
		return CanonicalQuota(strconv.FormatInt(int64(n), 10), allowMonthly)
	case int:
		return CanonicalQuota(strconv.Itoa(n), allowMonthly)
	case int64:
		return CanonicalQuota(strconv.FormatInt(n, 10), allowMonthly)
	case int32:
		return CanonicalQuota(strconv.FormatInt(int64(n), 10), allowMonthly)
	default:
		return "", fmt.Errorf("invalid quota value")
	}
}

// CheckCountedQuota returns ErrQuotaExceeded when currentCount has reached a finite limit.
func CheckCountedQuota(parsed ParsedQuota, key string, currentCount int) error {
	if parsed.Window == QuotaWindowUnlimited || parsed.Limit <= 0 {
		return nil
	}
	if currentCount >= parsed.Limit {
		return errors.New(ErrQuotaExceeded + ": " + key)
	}
	return nil
}

// CheckPlanRecordsQuota compares currentCount with the plan's record quota.
// For a monthly quota, currentCount must already be this month's count.
func CheckPlanRecordsQuota(plan *models.Plan, modelName string, currentCount int) error {
	key := RecordsQuotaKey(modelName)
	parsed, err := ParsePlanQuota(plan, key)
	if err != nil {
		return err
	}
	return CheckCountedQuota(parsed, key, currentCount)
}

// CheckPlanAppUsersQuota returns ErrQuotaExceeded when currentCount >= max_app_users.
func CheckPlanAppUsersQuota(plan *models.Plan, currentCount int) error {
	parsed, err := ParsePlanQuota(plan, QuotaKeyAppUsers)
	if err != nil {
		return err
	}
	return CheckCountedQuota(parsed, QuotaKeyAppUsers, currentCount)
}

// RecordsQuotaKey builds max_records.<model> quota key.
func RecordsQuotaKey(modelName string) string {
	return QuotaKeyRecordsPrefix + strings.TrimSpace(modelName)
}

// ComputeReadGraceByModel returns per-model true when read grace applied under the plan.
func ComputeReadGraceByModel(role *models.Role, plan *models.Plan) map[string]bool {
	out := make(map[string]bool)
	if role == nil || plan == nil {
		return out
	}
	modelsSet := make(map[string]struct{})
	if role.APIPermissions != nil {
		for k := range role.APIPermissions {
			if k != "*" {
				modelsSet[k] = struct{}{}
			}
		}
	}
	if plan.APIPermissions != nil {
		for k := range plan.APIPermissions {
			if k != "*" {
				modelsSet[k] = struct{}{}
			}
		}
	}
	roleBypasses := RoleBypassesDataACL(role)
	for modelName := range modelsSet {
		var roleAP *models.APIPermission
		if roleBypasses {
			roleAP = allAPIPermission()
		} else {
			roleAP, _ = LookupAPIPermission(role, modelName)
			if roleAP == nil {
				roleAP = noneAPIPermission()
			}
		}
		planAP, ok := LookupPlanAPIPermission(plan, modelName)
		if !ok || planAP == nil {
			planAP = allAPIPermission()
		}
		_, grace := IntersectAPIPermission(roleAP, planAP)
		if grace {
			out[modelName] = true
		}
	}
	return out
}
