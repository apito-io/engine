package utility

import (
	"testing"
	"time"

	"github.com/apito-io/engine/models"
)

func TestMinScopeLattice(t *testing.T) {
	if got := MinScope(OpRead, "all", "own"); got != "own" {
		t.Fatalf("min(all,own)=%s want own", got)
	}
	if got := MinScope(OpCreate, "all", "own"); got != "none" {
		t.Fatalf("create min with own → none, got %s", got)
	}
	if got := MinScope(OpUpdate, "auth", "all"); got != "auth" {
		t.Fatalf("min(auth,all)=%s want auth", got)
	}
}

func TestIntersectAPIPermissionReadGrace(t *testing.T) {
	role := &models.APIPermission{Read: "all", Create: "all", Update: "own", Delete: "none"}
	plan := &models.APIPermission{Read: "none", Create: "none", Update: "all", Delete: "all"}
	out, grace := IntersectAPIPermission(role, plan)
	if !grace {
		t.Fatal("expected read grace when plan.read=none")
	}
	if out.Read != "all" {
		t.Fatalf("read grace should keep role.read=all, got %s", out.Read)
	}
	if out.Create != "none" || out.Update != "own" || out.Delete != "none" {
		t.Fatalf("mutations must use min: %#v", out)
	}
}

func TestIntersectRoleWithPlanClampsAdmin(t *testing.T) {
	role := &models.Role{
		ID:      "admin",
		IsAdmin: true,
		APIPermissions: map[string]*models.APIPermission{
			"student": {Read: "all", Create: "all", Update: "all", Delete: "all"},
		},
	}
	plan := &models.Plan{
		ID: "free",
		APIPermissions: map[string]*models.APIPermission{
			"student": {Read: "all", Create: "none", Update: "none", Delete: "none"},
		},
	}
	out := IntersectRoleWithPlan(role, plan)
	if out.IsAdmin {
		t.Fatal("IsAdmin must be cleared under a plan")
	}
	if !out.PlanClamped {
		t.Fatal("PlanClamped must be set")
	}
	if RoleBypassesDataACL(out) {
		t.Fatal("admin id must not bypass ACL when PlanClamped")
	}
	perm := EffectivePermission(out, "student")
	if perm.Create != "none" || perm.Read != "all" {
		t.Fatalf("expected read all / create none, got %#v", perm)
	}
	// Original role must be untouched.
	if !role.IsAdmin || role.PlanClamped {
		t.Fatal("source role must not be mutated")
	}
}

func TestIntersectRoleWithPlanAdminEmptyPermsUsesPlanCeiling(t *testing.T) {
	role := &models.Role{ID: "admin", IsAdmin: true}
	plan := &models.Plan{
		ID: "free",
		APIPermissions: map[string]*models.APIPermission{
			"branch": {Read: "all", Create: "all", Update: "all", Delete: "none"},
		},
	}
	out := IntersectRoleWithPlan(role, plan)
	if out.IsAdmin {
		t.Fatal("IsAdmin must be cleared under a plan")
	}
	perm := EffectivePermission(out, "branch")
	if perm.Read != "all" || perm.Create != "all" || perm.Delete != "none" {
		t.Fatalf("admin∩plan should keep plan ceiling, got %#v", perm)
	}
}

func TestIntersectRoleWithPlanWildcardPlanExpandsProjectModelsForAdmin(t *testing.T) {
	role := &models.Role{ID: "admin", IsAdmin: true}
	plan := &models.Plan{
		ID: "ultra",
		APIPermissions: map[string]*models.APIPermission{
			"*":        {Read: "all", Create: "all", Update: "all", Delete: "all"},
			"employee": {Read: "all", Create: "none", Update: "none", Delete: "none"},
		},
	}
	out := IntersectRoleWithPlan(role, plan, "supplier", "order", "employee")
	if out.IsAdmin || !out.PlanClamped {
		t.Fatalf("expected clamped non-admin role, got IsAdmin=%v PlanClamped=%v", out.IsAdmin, out.PlanClamped)
	}
	if perm := EffectivePermission(out, "supplier"); perm.Read != "all" || perm.Create != "all" || perm.Delete != "all" {
		t.Fatalf("supplier permission under wildcard plan = %#v, want all", perm)
	}
	if perm := EffectivePermission(out, "order"); perm.Read != "all" || perm.Delete != "all" {
		t.Fatalf("order permission under wildcard plan = %#v, want all", perm)
	}
	if perm := EffectivePermission(out, "employee"); perm.Read != "all" || perm.Create != "none" || perm.Delete != "none" {
		t.Fatalf("employee override = %#v, want read=all/mutations=none", perm)
	}
	// Explicit keys must exist on out.APIPermissions for myEffectivePermissions / Casbin SDK.
	if out.APIPermissions["supplier"] == nil || out.APIPermissions["order"] == nil {
		t.Fatalf("expected explicit project model keys on clamped admin role, got %#v", out.APIPermissions)
	}
	if !ArrayContains(out.LogicExecutions, "*") {
		t.Fatalf("expected clamped admin to retain wildcard LogicExecutions under permissive plan, got %v", out.LogicExecutions)
	}
	// Without projectModels passed, LookupAPIPermission still falls back to "*" for clamped admin.
	outNoModels := IntersectRoleWithPlan(role, plan)
	if perm := EffectivePermission(outNoModels, "supplier"); perm.Read != "all" || perm.Delete != "all" {
		t.Fatalf("wildcard fallback without projectModels = %#v, want all", perm)
	}
	// Plan with explicit logic list clamps admin logic to that list.
	restrictedPlan := &models.Plan{ID: "basic", LogicExecutions: []string{"export_pdf"}}
	outRestricted := IntersectRoleWithPlan(role, restrictedPlan)
	if len(outRestricted.LogicExecutions) != 1 || outRestricted.LogicExecutions[0] != "export_pdf" {
		t.Fatalf("expected plan logic allowlist for clamped admin, got %v", outRestricted.LogicExecutions)
	}
}

func TestIntersectRoleWithPlanNonAdminDoesNotGainWildcard(t *testing.T) {
	role := &models.Role{
		ID: "manager",
		APIPermissions: map[string]*models.APIPermission{
			"order": {Read: "all", Create: "all", Update: "all", Delete: "none"},
		},
	}
	plan := &models.Plan{
		ID: "ultra",
		APIPermissions: map[string]*models.APIPermission{
			"*": {Read: "all", Create: "all", Update: "all", Delete: "all"},
		},
	}
	out := IntersectRoleWithPlan(role, plan, "supplier", "order")
	if perm := EffectivePermission(out, "supplier"); perm.Read != "none" || perm.Create != "none" {
		t.Fatalf("non-admin must not gain access to unlisted model supplier: %#v", perm)
	}
	if perm := EffectivePermission(out, "order"); perm.Read != "all" || perm.Delete != "none" {
		t.Fatalf("manager order permission = %#v", perm)
	}
}

func TestCustomRoleWildcardDoesNotExposeUnlistedModels(t *testing.T) {
	role := &models.Role{
		ID: "star_reader",
		APIPermissions: map[string]*models.APIPermission{
			"*":    {Read: "all", Create: "none", Update: "none", Delete: "none"},
			"post": {Read: "all", Create: "none", Update: "none", Delete: "none"},
		},
	}
	if perm := EffectivePermission(role, "post"); perm.Read != "all" {
		t.Fatalf("explicit post read = %#v, want all", perm)
	}
	if perm := EffectivePermission(role, "secret"); perm.Read != "none" || perm.Create != "none" {
		t.Fatalf("unlisted model secret must be denied under custom '*' role: %#v", perm)
	}
	plan := &models.Plan{
		ID: "ultra",
		APIPermissions: map[string]*models.APIPermission{
			"*": {Read: "all", Create: "all", Update: "all", Delete: "all"},
		},
	}
	clamped := IntersectRoleWithPlan(role, plan, "post", "secret")
	if perm := EffectivePermission(clamped, "secret"); perm.Read != "none" || perm.Create != "none" {
		t.Fatalf("clamped non-admin custom '*' role must not gain unlisted secret: %#v", perm)
	}
	if perm := EffectivePermission(clamped, "post"); perm.Read != "all" {
		t.Fatalf("clamped custom role explicit post read = %#v", perm)
	}
}

func TestParsePlanQuotaAcceptsQuotedFallbackKey(t *testing.T) {
	plan := &models.Plan{Quotas: map[string]models.QuotaValue{`"max_records.order"`: "500"}}
	if err := CheckPlanRecordsQuota(plan, "order", 499); err != nil {
		t.Fatalf("under limit should pass: %v", err)
	}
	if err := CheckPlanRecordsQuota(plan, "order", 500); err == nil {
		t.Fatal("at limit should block")
	}
}

func TestIntersectRoleWithPlanNilIsPassthroughClone(t *testing.T) {
	role := &models.Role{ID: "teacher", IsAdmin: false, IsProjectUser: true}
	out := IntersectRoleWithPlan(role, nil)
	if out == role {
		t.Fatal("must clone")
	}
	if out.ID != "teacher" || out.PlanClamped {
		t.Fatalf("nil plan should not clamp: %#v", out)
	}
}

func TestCheckPlanRecordsQuotaBlocksCreateOnlySemantics(t *testing.T) {
	plan := &models.Plan{Quotas: map[string]models.QuotaValue{"max_records.student": "2"}}
	if err := CheckPlanRecordsQuota(plan, "student", 1); err != nil {
		t.Fatal("under limit should pass")
	}
	if err := CheckPlanRecordsQuota(plan, "student", 2); err == nil {
		t.Fatal("at limit should block")
	}
	if err := CheckPlanRecordsQuota(plan, "student", 5); err == nil {
		t.Fatal("over limit should block")
	}
	if err := CheckPlanRecordsQuota(nil, "student", 100); err != nil {
		t.Fatal("nil plan unlimited")
	}
	for _, raw := range []models.QuotaValue{"0", "-1"} {
		open := &models.Plan{Quotas: map[string]models.QuotaValue{"max_records.student": raw}}
		if err := CheckPlanRecordsQuota(open, "student", 100); err != nil {
			t.Fatalf("%s should be unlimited: %v", raw, err)
		}
	}
	monthly := &models.Plan{Quotas: map[string]models.QuotaValue{"max_records.student": "M2"}}
	parsed, err := ParsePlanQuota(monthly, "max_records.student")
	if err != nil || parsed.Window != QuotaWindowMonthly || parsed.Limit != 2 {
		t.Fatalf("M2 parse = %#v %v", parsed, err)
	}
	if err := CheckPlanRecordsQuota(monthly, "student", 1); err != nil {
		t.Fatal("under monthly limit should pass")
	}
	if err := CheckPlanRecordsQuota(monthly, "student", 2); err == nil {
		t.Fatal("monthly limit should block at 2")
	}
	if _, err := ParseQuotaValue("M0", true); err == nil {
		t.Fatal("M0 must be rejected")
	}
	if _, err := ParseQuotaValue("nope", true); err == nil {
		t.Fatal("text must be rejected")
	}
	if _, err := ParseQuotaValue("M5", false); err == nil {
		t.Fatal("monthly quota must be rejected for non-record keys")
	}
	bad := &models.Plan{Quotas: map[string]models.QuotaValue{"max_records.student": "nope"}}
	if err := CheckPlanRecordsQuota(bad, "student", 0); err == nil {
		t.Fatal("bad stored quota must error")
	}
	from, until := DhakaMonthBounds(time.Date(2026, 11, 10, 15, 0, 0, 0, time.UTC))
	if from != "2026-11-01" || until != "2026-12-01" {
		t.Fatalf("dhaka month = %s %s", from, until)
	}
}

func TestComputeReadGraceByModel(t *testing.T) {
	role := &models.Role{
		APIPermissions: map[string]*models.APIPermission{
			"ledger": {Read: "all", Create: "all", Update: "all", Delete: "all"},
		},
	}
	plan := &models.Plan{
		APIPermissions: map[string]*models.APIPermission{
			"ledger": {Read: "none", Create: "none", Update: "none", Delete: "none"},
		},
	}
	grace := ComputeReadGraceByModel(role, plan)
	if !grace["ledger"] {
		t.Fatal("expected grace on ledger")
	}
}

func TestPlanAllowsLogic(t *testing.T) {
	if !PlanAllowsLogic(nil, "anything") {
		t.Fatal("nil plan allows all")
	}
	p := &models.Plan{LogicExecutions: []string{"*"}}
	if !PlanAllowsLogic(p, "fn") {
		t.Fatal("* allows all")
	}
	p.LogicExecutions = []string{"export_marks"}
	if PlanAllowsLogic(p, "other") {
		t.Fatal("should deny other")
	}
	if !PlanAllowsLogic(p, "export_marks") {
		t.Fatal("should allow listed fn")
	}
}
