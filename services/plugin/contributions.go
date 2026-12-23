package plugin

import (
	"regexp"
	"sort"
	"strings"

	"github.com/apito-io/types/protobuff"
	"google.golang.org/protobuf/types/known/structpb"
)

// Contributions is the signed + runtime plugin surface: API, UI, fields.
// Absence of a section means the plugin does not contribute that surface.
type Contributions struct {
	API     *APIContribution             `json:"api,omitempty" yaml:"api,omitempty"`
	UI      *UIContribution              `json:"ui,omitempty" yaml:"ui,omitempty"`
	Fields  []FieldContribution          `json:"fields,omitempty" yaml:"fields,omitempty"`
	Payment *PaymentProviderContribution `json:"payment,omitempty" yaml:"payment,omitempty"`
	Events  *EventsContribution          `json:"events,omitempty" yaml:"events,omitempty"`
	// RecordFields are values the plugin keeps on host records (tenants, subscriptions, ...).
	RecordFields []RecordFieldContribution `json:"record_fields,omitempty" yaml:"record_fields,omitempty"`
	// Billing asks the host to check billing changes with the plugin before writing them.
	Billing *BillingContribution `json:"billing,omitempty" yaml:"billing,omitempty"`
	// EngineAccess asks for a system API token with these capabilities.
	EngineAccess *EngineAccessContribution `json:"engine_access,omitempty" yaml:"engine_access,omitempty"`
}

// APIContribution describes GraphQL, REST, and events.
type APIContribution struct {
	Scope     string          `json:"scope,omitempty" yaml:"scope,omitempty"` // system | project
	Queries   []APIOperation  `json:"queries,omitempty" yaml:"queries,omitempty"`
	Mutations []APIOperation  `json:"mutations,omitempty" yaml:"mutations,omitempty"`
	REST      []RESTOperation `json:"rest,omitempty" yaml:"rest,omitempty"`
	Events    []string        `json:"events,omitempty" yaml:"events,omitempty"`
}

// APIOperation is one GraphQL query or mutation.
type APIOperation struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	Args        string `json:"args,omitempty" yaml:"args,omitempty"`
	Returns     string `json:"returns,omitempty" yaml:"returns,omitempty"`
	// Capability (an access-token capability id such as settings.write) opens a system
	// field to apt_ access tokens that hold it. Without one, access tokens can't call it.
	Capability string `json:"capability,omitempty" yaml:"capability,omitempty"`
}

// RESTOperation is one REST endpoint.
type RESTOperation struct {
	Method      string `json:"method" yaml:"method"`
	Path        string `json:"path" yaml:"path"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	// Access is protected (default) or public. Query project_id never changes this.
	Access string `json:"access,omitempty" yaml:"access,omitempty"`
	// Capability, when set, limits the route to console members and apt_ access tokens
	// that hold it; project API keys and app users get 403. Only on protected routes.
	Capability string `json:"capability,omitempty" yaml:"capability,omitempty"`
}

// UIContribution describes console routes, nav, and settings.
type UIContribution struct {
	Available    bool              `json:"ui_available" yaml:"ui_available"`
	Routes       []UIRoute         `json:"routes,omitempty" yaml:"routes,omitempty"`
	Navigation   []NavPlacement    `json:"navigation,omitempty" yaml:"navigation,omitempty"`
	Settings     []SettingsSurface `json:"settings,omitempty" yaml:"settings,omitempty"`
	ComponentIDs []string          `json:"component_ids,omitempty" yaml:"component_ids,omitempty"`
}

// UIRoute is a console plugin route.
type UIRoute struct {
	Path  string `json:"path" yaml:"path"`
	Title string `json:"title,omitempty" yaml:"title,omitempty"`
}

// NavPlacement is an allowlisted sidebar insert.
type NavPlacement struct {
	// Area is the sidebar: console (default, the project console) or workspace (the
	// workspace sidebar, for system plugins). Group names a host section of that sidebar.
	Area     string `json:"area,omitempty" yaml:"area,omitempty"`
	After    string `json:"after,omitempty" yaml:"after,omitempty"`
	Before   string `json:"before,omitempty" yaml:"before,omitempty"`
	Group    string `json:"group,omitempty" yaml:"group,omitempty"`
	Settings bool   `json:"settings,omitempty" yaml:"settings,omitempty"`
	Hidden   bool   `json:"hidden,omitempty" yaml:"hidden,omitempty"`
	Label    string `json:"label,omitempty" yaml:"label,omitempty"`
	Path     string `json:"path,omitempty" yaml:"path,omitempty"`
	Icon     string `json:"icon,omitempty" yaml:"icon,omitempty"`
}

// SettingsSurface is a host settings page for the plugin. Group names the host settings
// section it sits in (empty: the plugin pages).
type SettingsSurface struct {
	Group string `json:"group,omitempty" yaml:"group,omitempty"`
	Path  string `json:"path,omitempty" yaml:"path,omitempty"`
	Label string `json:"label,omitempty" yaml:"label,omitempty"`
}

// FieldContribution is a model/content field renderer bound to a core storage type.
type FieldContribution struct {
	ID               string `json:"id" yaml:"id"`
	Label            string `json:"label" yaml:"label"`
	Icon             string `json:"icon,omitempty" yaml:"icon,omitempty"`
	StorageType      string `json:"storage_type" yaml:"storage_type"`
	FormComponent    string `json:"form_component,omitempty" yaml:"form_component,omitempty"`
	DisplayComponent string `json:"display_component,omitempty" yaml:"display_component,omitempty"`
	ValidationSchema string `json:"validation_schema,omitempty" yaml:"validation_schema,omitempty"`
	ContentForm      bool   `json:"content_form" yaml:"content_form"`
}

// RuntimeAPISnapshot is SchemaRegister / RESTApiRegister truth captured at load.
type RuntimeAPISnapshot struct {
	Queries   []APIOperation
	Mutations []APIOperation
	REST      []RESTOperation
}

var contribIndex = map[string]*Contributions{}

var allowedNavKeys = map[string]struct{}{
	"content": {}, "database": {}, "model": {}, "users": {}, "storage": {},
	"graphql": {}, "rest": {}, "auth": {}, "logic": {}, "plugins": {},
	"settings": {},
}

// Nav areas. Console anchors are allowlisted; workspace anchors and groups are host keys,
// only checked for shape (the console places an item at the end of its group when the
// anchor is not there).
const (
	NavAreaConsole   = "console"
	NavAreaWorkspace = "workspace"
)

var hostNavKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

var allowedStorageTypes = map[string]struct{}{
	"text": {}, "media": {}, "object": {}, "multiline": {}, "date": {},
	"number": {}, "boolean": {}, "list": {}, "geo": {}, "repeated": {},
}

// SetPluginContributions records declared + merged contributions for a plugin id.
// A payment block is registered or the whole call fails and the previous provider binding is removed.
func SetPluginContributions(id string, c *Contributions) error {
	id = strings.TrimSpace(id)
	capMu.Lock()
	if c == nil || c.Empty() {
		delete(contribIndex, id)
		capMu.Unlock()
		UnregisterPaymentProvider(id)
		return nil
	}
	copied := c.Clone()
	copied.RecordFields = NormalizeRecordFields(copied.RecordFields)
	copied.Billing = NormalizeBillingContribution(copied.Billing)
	copied.EngineAccess = NormalizeEngineAccess(copied.EngineAccess)
	if err := ValidateAPICapabilities(copied.API); err != nil {
		delete(contribIndex, id)
		capMu.Unlock()
		UnregisterPaymentProvider(id)
		return err
	}
	if err := validateHostContracts(copied); err != nil {
		delete(contribIndex, id)
		capMu.Unlock()
		UnregisterPaymentProvider(id)
		return err
	}
	contribIndex[id] = copied
	capMu.Unlock()
	if copied.Payment == nil {
		UnregisterPaymentProvider(id)
		return nil
	}
	if err := RegisterPaymentProvider(id, copied.Payment); err != nil {
		UnregisterPaymentProvider(id)
		return err
	}
	return nil
}

// ContributionsFor returns merged contributions for a plugin id.
func ContributionsFor(id string) *Contributions {
	capMu.RLock()
	defer capMu.RUnlock()
	src := contribIndex[id]
	if src == nil {
		return nil
	}
	return src.Clone()
}

// MergeRuntimeContributions overlays live SchemaRegister/REST metadata onto declared contributions.
func MergeRuntimeContributions(id string, snap *RuntimeAPISnapshot) {
	id = strings.TrimSpace(id)
	if id == "" || snap == nil {
		return
	}
	capMu.Lock()
	defer capMu.Unlock()
	current := contribIndex[id]
	if current == nil {
		current = &Contributions{}
	}
	merged := MergeContributions(current, snap, nil)
	if merged == nil || merged.Empty() {
		delete(contribIndex, id)
		return
	}
	contribIndex[id] = merged
}

// MergeContributions prefers runtime API names, keeps declared UI/fields, fills defaults.
func MergeContributions(declared *Contributions, snap *RuntimeAPISnapshot, defaults *Contributions) *Contributions {
	out := &Contributions{}
	if defaults != nil {
		out = defaults.Clone()
	}
	if declared != nil {
		if declared.API != nil {
			out.API = mergeAPI(out.API, declared.API, false)
		}
		if declared.UI != nil {
			out.UI = declared.UI.clone()
		}
		if len(declared.Fields) > 0 {
			out.Fields = cloneFields(declared.Fields)
		}
		if declared.Payment != nil {
			out.Payment = clonePayment(declared.Payment)
		}
		if declared.Events != nil {
			out.Events = cloneEvents(declared.Events)
		}
		if len(declared.RecordFields) > 0 {
			out.RecordFields = cloneRecordFields(declared.RecordFields)
		}
		if declared.Billing != nil {
			out.Billing = cloneBilling(declared.Billing)
		}
		if declared.EngineAccess != nil {
			out.EngineAccess = cloneEngineAccess(declared.EngineAccess)
		}
	}
	if snap != nil && !snap.empty() {
		if out.API == nil {
			out.API = &APIContribution{}
		}
		if len(snap.Queries) > 0 {
			out.API.Queries = overlayOpCapabilities(cloneOps(snap.Queries), out.API.Queries)
		}
		if len(snap.Mutations) > 0 {
			out.API.Mutations = overlayOpCapabilities(cloneOps(snap.Mutations), out.API.Mutations)
		}
		if len(snap.REST) > 0 {
			prev := []RESTOperation{}
			if out.API != nil {
				prev = out.API.REST
			}
			out.API.REST = overlayRESTAccess(cloneREST(snap.REST), prev)
		}
	}
	if out.Empty() {
		return nil
	}
	return NormalizeContributions(out)
}

// hostKey keeps a host-chosen sidebar key (group or anchor) of the right shape, else "".
func hostKey(k string) string {
	k = strings.TrimSpace(k)
	if hostNavKeyPattern.MatchString(k) {
		return k
	}
	return ""
}

// NormalizeContributions drops unknown nav anchors, areas and storage types.
func NormalizeContributions(c *Contributions) *Contributions {
	if c == nil {
		return nil
	}
	out := c.Clone()
	if out.UI != nil {
		var nav []NavPlacement
		for _, n := range out.UI.Navigation {
			n.Area = strings.ToLower(strings.TrimSpace(n.Area))
			if n.Area == "" {
				n.Area = NavAreaConsole
			}
			switch n.Area {
			case NavAreaConsole:
				if n.After != "" {
					if _, ok := allowedNavKeys[n.After]; !ok {
						n.After = ""
					}
				}
				if n.Before != "" {
					if _, ok := allowedNavKeys[n.Before]; !ok {
						n.Before = ""
					}
				}
			case NavAreaWorkspace:
				n.After, n.Before = hostKey(n.After), hostKey(n.Before)
			default:
				continue // an unknown sidebar
			}
			n.Group = hostKey(n.Group)
			nav = append(nav, n)
		}
		out.UI.Navigation = nav
		for i := range out.UI.Settings {
			out.UI.Settings[i].Group = hostKey(out.UI.Settings[i].Group)
		}
	}
	var fields []FieldContribution
	for _, f := range out.Fields {
		f.StorageType = strings.ToLower(strings.TrimSpace(f.StorageType))
		if f.StorageType == "" {
			f.StorageType = "text"
		}
		if _, ok := allowedStorageTypes[f.StorageType]; !ok {
			continue
		}
		fields = append(fields, f)
	}
	out.Fields = fields
	if out.API != nil {
		for i := range out.API.REST {
			out.API.REST[i].Access = normalizeRESTAccess(out.API.REST[i].Access)
			out.API.REST[i].Capability = strings.TrimSpace(out.API.REST[i].Capability)
		}
		for i := range out.API.Queries {
			out.API.Queries[i].Capability = strings.TrimSpace(out.API.Queries[i].Capability)
		}
		for i := range out.API.Mutations {
			out.API.Mutations[i].Capability = strings.TrimSpace(out.API.Mutations[i].Capability)
		}
	}
	if out.API != nil && out.API.Scope != "" {
		scope := strings.ToLower(strings.TrimSpace(out.API.Scope))
		if scope != "system" && scope != "project" {
			out.API.Scope = ""
		} else {
			out.API.Scope = scope
		}
	}
	out.Payment = NormalizePaymentContribution(out.Payment)
	out.Events = NormalizeEventsContribution(out.Events)
	out.RecordFields = NormalizeRecordFields(out.RecordFields)
	out.Billing = NormalizeBillingContribution(out.Billing)
	out.EngineAccess = NormalizeEngineAccess(out.EngineAccess)
	return out
}

// SnapshotRuntimeAPI extracts operation metadata from plugin register payloads.
func SnapshotRuntimeAPI(schemas *protobuff.ThirdPartyGraphQLSchemas, apis []*protobuff.ThirdPartyRESTApi) *RuntimeAPISnapshot {
	snap := &RuntimeAPISnapshot{}
	if schemas != nil {
		snap.Queries = graphqlOpsFromStruct(schemas.Queries)
		snap.Mutations = graphqlOpsFromStruct(schemas.Mutations)
	}
	for _, api := range apis {
		if api == nil {
			continue
		}
		snap.REST = append(snap.REST, RESTOperation{
			Method:      strings.ToUpper(strings.TrimSpace(api.Method)),
			Path:        api.Path,
			Description: api.Description,
			Access:      restAccessFromSchema(api.Schema),
		})
	}
	sort.Slice(snap.REST, func(i, j int) bool {
		if snap.REST[i].Method == snap.REST[j].Method {
			return snap.REST[i].Path < snap.REST[j].Path
		}
		return snap.REST[i].Method < snap.REST[j].Method
	})
	return snap
}

func graphqlOpsFromStruct(s *structpb.Struct) []APIOperation {
	if s == nil {
		return nil
	}
	m := s.AsMap()
	names := make([]string, 0, len(m))
	for name := range m {
		if name == "__objectTypes" {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]APIOperation, 0, len(names))
	for _, name := range names {
		op := APIOperation{Name: name}
		if fieldMap, ok := m[name].(map[string]interface{}); ok {
			if d, ok := fieldMap["description"].(string); ok {
				op.Description = d
			}
			if t, ok := fieldMap["type"].(string); ok {
				op.Returns = t
			}
		}
		out = append(out, op)
	}
	return out
}

// Empty reports whether no surface is declared.
func (c *Contributions) Empty() bool {
	if c == nil {
		return true
	}
	if c.API != nil && (len(c.API.Queries) > 0 || len(c.API.Mutations) > 0 || len(c.API.REST) > 0 || len(c.API.Events) > 0) {
		return false
	}
	if c.UI != nil && (c.UI.Available || len(c.UI.Routes) > 0 || len(c.UI.Navigation) > 0 || len(c.UI.Settings) > 0) {
		return false
	}
	if c.Payment != nil || c.Events != nil || c.Billing != nil || c.EngineAccess != nil || len(c.RecordFields) > 0 {
		return false
	}
	return len(c.Fields) == 0
}

// Clone deep-copies contributions.
func (c *Contributions) Clone() *Contributions {
	if c == nil {
		return nil
	}
	out := &Contributions{
		API:     mergeAPI(nil, c.API, true),
		UI:      c.UI.clone(),
		Fields:  cloneFields(c.Fields),
		Payment: clonePayment(c.Payment),
		Events:  cloneEvents(c.Events),

		RecordFields: cloneRecordFields(c.RecordFields),
		Billing:      cloneBilling(c.Billing),
		EngineAccess: cloneEngineAccess(c.EngineAccess),
	}
	return out
}

func (u *UIContribution) clone() *UIContribution {
	if u == nil {
		return nil
	}
	out := *u
	if u.Routes != nil {
		out.Routes = append([]UIRoute{}, u.Routes...)
	}
	if u.Navigation != nil {
		out.Navigation = append([]NavPlacement{}, u.Navigation...)
	}
	if u.Settings != nil {
		out.Settings = append([]SettingsSurface{}, u.Settings...)
	}
	if u.ComponentIDs != nil {
		out.ComponentIDs = append([]string{}, u.ComponentIDs...)
	}
	return &out
}

func mergeAPI(base, overlay *APIContribution, copyOnly bool) *APIContribution {
	if overlay == nil && base == nil {
		return nil
	}
	out := &APIContribution{}
	if base != nil {
		out.Scope = base.Scope
		out.Queries = cloneOps(base.Queries)
		out.Mutations = cloneOps(base.Mutations)
		out.REST = cloneREST(base.REST)
		out.Events = append([]string{}, base.Events...)
	}
	if overlay != nil && !copyOnly {
		if overlay.Scope != "" {
			out.Scope = overlay.Scope
		}
		if len(overlay.Queries) > 0 {
			out.Queries = cloneOps(overlay.Queries)
		}
		if len(overlay.Mutations) > 0 {
			out.Mutations = cloneOps(overlay.Mutations)
		}
		if len(overlay.REST) > 0 {
			out.REST = cloneREST(overlay.REST)
		}
		if overlay.Events != nil {
			out.Events = append([]string{}, overlay.Events...)
		}
	} else if overlay != nil && copyOnly {
		out.Scope = overlay.Scope
		out.Queries = cloneOps(overlay.Queries)
		out.Mutations = cloneOps(overlay.Mutations)
		out.REST = cloneREST(overlay.REST)
		out.Events = append([]string{}, overlay.Events...)
	}
	return out
}

func normalizeRESTAccess(access string) string {
	switch strings.ToLower(strings.TrimSpace(access)) {
	case "public":
		return "public"
	case "protected":
		return "protected"
	default:
		return ""
	}
}

func restAccessFromSchema(schema *structpb.Struct) string {
	if schema == nil {
		return ""
	}
	raw, _ := schema.AsMap()["_apito"].(map[string]interface{})
	if raw == nil {
		return ""
	}
	access, _ := raw["access"].(string)
	return normalizeRESTAccess(access)
}

func overlayRESTAccess(runtime, declared []RESTOperation) []RESTOperation {
	by := map[string]RESTOperation{}
	for _, d := range declared {
		by[strings.ToUpper(d.Method)+" "+d.Path] = d
	}
	for i := range runtime {
		d := by[strings.ToUpper(runtime[i].Method)+" "+runtime[i].Path]
		if runtime[i].Access == "" {
			runtime[i].Access = d.Access
		}
		// The capability comes from the manifest only; a plugin can't widen it at runtime.
		runtime[i].Capability = d.Capability
	}
	return runtime
}

// overlayOpCapabilities copies manifest capabilities onto runtime GraphQL operations by name.
func overlayOpCapabilities(runtime, declared []APIOperation) []APIOperation {
	by := map[string]string{}
	for _, d := range declared {
		by[d.Name] = d.Capability
	}
	for i := range runtime {
		runtime[i].Capability = by[runtime[i].Name]
	}
	return runtime
}

func cloneOps(in []APIOperation) []APIOperation {
	if in == nil {
		return nil
	}
	return append([]APIOperation{}, in...)
}

func cloneREST(in []RESTOperation) []RESTOperation {
	if in == nil {
		return nil
	}
	return append([]RESTOperation{}, in...)
}

func cloneFields(in []FieldContribution) []FieldContribution {
	if in == nil {
		return nil
	}
	return append([]FieldContribution{}, in...)
}

func (s *RuntimeAPISnapshot) empty() bool {
	return s == nil || (len(s.Queries) == 0 && len(s.Mutations) == 0 && len(s.REST) == 0)
}

// validateHostContracts checks the events, record field, billing and engine access blocks.
// A plugin with an invalid block loads without any contributions, so it can't half-apply.
func validateHostContracts(c *Contributions) error {
	if c.Events != nil {
		if err := ValidateEventsContribution(c.Events); err != nil {
			return err
		}
	}
	if len(c.RecordFields) > 0 {
		if err := ValidateRecordFields(NormalizeRecordFields(c.RecordFields)); err != nil {
			return err
		}
	}
	if c.Billing != nil {
		if err := ValidateBillingContribution(NormalizeBillingContribution(c.Billing)); err != nil {
			return err
		}
	}
	if c.EngineAccess != nil {
		if err := ValidateEngineAccess(NormalizeEngineAccess(c.EngineAccess)); err != nil {
			return err
		}
	}
	return nil
}
