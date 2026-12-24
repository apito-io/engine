package mcp

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/apito-io/engine/schemas/enums"
	"github.com/tailor-platform/graphql"
	"github.com/tailor-platform/graphql/language/ast"
	"github.com/tailor-platform/graphql/language/parser"
)

// The remote MCP surface (v2) is a small set of task-shaped tools. Each tool is
// purely read or purely write and, where it groups several engine operations,
// takes an `action`. Parameters are generated from the GraphQL variables of the
// operation behind each action, so the schema a model sees always matches what
// the engine accepts. The older per-operation names in operations.go stay as the
// internal layer used by ExecuteTool.

// Kind says whether a tool reads, writes, or manages the session scope.
type Kind string

const (
	KindRead  Kind = "read"
	KindWrite Kind = "write"
	KindScope Kind = "scope"
)

// ToolSpec is one tool on the remote MCP surface.
type ToolSpec struct {
	Name        string
	Title       string
	Description string
	Kind        Kind
	Destructive bool // at least one action removes or overwrites data
	Idempotent  bool
	ProOnly     bool
	// Actions lists the operations behind the tool. A tool with a single action
	// named "" takes no `action` argument.
	Actions []ActionSpec
}

// ActionSpec is one action of a tool.
type ActionSpec struct {
	Name    string
	Summary string
	// Op is the key of the engine operation in operations.go. Empty for local
	// actions handled inside the adapter (Local).
	Op    string
	Local string
	// Params documents local actions, or overrides/extends generated params.
	Params      []Param
	Fixed       map[string]any // GraphQL variables set by the adapter, never by the caller
	Destructive bool
	ProOnly     bool
	Example     map[string]any
}

// Param is one argument a caller may send.
type Param struct {
	Name        string
	GQLVar      string // variable in the operation; empty for local params
	Type        string // string, integer, number, boolean, object, array
	Items       string // element type for arrays
	Enum        []string
	Required    bool
	Description string
	FromScope   bool // filled from the session scope when omitted (project_id, tenant_id)
	Default     any  // sent when the caller omits the param
}

// Publicly visible names for engine variables, so every tool says `model`, `id`
// and `data` for the same things.
var publicName = map[string]string{
	"model_name": "model",
	"_id":        "id",
	"payload":    "data",
}

// Variables filled from the session scope instead of being asked from the model.
var scopeVars = map[string]bool{"project_id": true, "tenant_id": true}

// Descriptions for engine variables. Keys are public names.
var paramDocs = map[string]string{
	"model":                   "Model name as listed by query_schema(action: list_models), e.g. \"product\".",
	"id":                      "Id of the item, from the matching query_* list.",
	"data":                    "Field values as an object, e.g. {\"name\": \"Pen\", \"price\": 10}.",
	"field_label":             "Field label; the identifier is derived from it (\"Unit Price\" → unit_price). For update this selects the field.",
	"field_type":              "Field type. text=short string, multiline=long text, number, boolean, date, media=file, list=array of values, geo, object=nested fields, repeated=list of objects.",
	"field_sub_type":          "Optional sub type: dropdown or multiSelect (with validation.fixed_list_elements), dynamicList.",
	"input_type":              "Value type: string, int, double, bool, geo, object, repeated. Usually implied by field_type; set for number fields (int or double).",
	"parent_field":            "Identifier of the parent object/repeated field when the field is nested.",
	"is_object_field":         "True when adding a field inside an object or repeated field.",
	"serial":                  "Position of the field in the model (1 = first).",
	"field_description":       "Help text shown in the Console.",
	"validation":              "Validation rules, e.g. {\"required\": true, \"unique\": false, \"fixed_list_elements\": [\"draft\", \"paid\"]}.",
	"field_name":              "Field identifier (snake_case) as shown by query_schema(action: get_model).",
	"new_name":                "New name.",
	"new_position":            "New position of the field (1 = first).",
	"move_type":               "How to move: reorder (default).",
	"parent_id":               "Parent field identifier for nested fields.",
	"single_record":           "True for a single-record (settings-like) model.",
	"single_page_model":       "True to make the model single-record.",
	"is_common_model":         "SaaS only: true for a model shared by every tenant.",
	"common_model_migration":  "SaaS only: how to move data when changing is_common_model.",
	"from_model":              "Model the relation starts from.",
	"to_model":                "Model the relation points to.",
	"forward_connection_type": "Relation from from_model to to_model: has_one or has_many.",
	"reverse_connection_type": "Relation from to_model back to from_model: has_one or has_many.",
	"known_as":                "Optional alias when two models have more than one relation.",
	"from_relation":           "Current forward cardinality (has_one/has_many), from query_schema(action: relation_graph).",
	"to_relation":             "Current reverse cardinality.",
	"target_from_relation":    "Wanted forward cardinality: has_one or has_many.",
	"target_to_relation":      "Wanted reverse cardinality: has_one or has_many.",
	"plan_hash":               "plan_hash returned by manage_relation(action: preview_transition).",
	"acknowledgement":         "Exact acknowledgement text returned by preview_transition when the change can lose data.",
	"name":                    "Name of the item.",
	"columns":                 "Field identifiers that together must be unique.",
	"connect":                 "Relations to add, e.g. {\"category_ids\": [\"<id>\"]}.",
	"disconnect":              "Relations to remove, e.g. {\"category_ids\": [\"<id>\"]}.",
	"status":                  "Status filter or value.",
	"limit":                   "Items per page.",
	"page":                    "Page number, starting at 1.",
	"offset":                  "Items to skip.",
	"search":                  "Free-text search across text fields.",
	"where":                   "Filter by field values, e.g. {\"status\": {\"eq\": \"active\"}}.",
	"q":                       "Search text.",
	"text":                    "Search text.",
	"changeset_id":            "Draft changeset id from query_schema_history(action: status). Omit for the current draft.",
	"version":                 "Published schema version number.",
	"source":                  "draft, live or effective.",
	"models":                  "Model names; omit for all models.",
	"model_names":             "Model names; omit for all models.",
	"tenant_id":               "SaaS tenant id. Defaults to the tenant chosen with use_project.",
	"project_id":              "Project id. Defaults to the project chosen with use_project.",
	"domain":                  "Tenant domain, e.g. shop.example.com.",
	"plan_tier":               "Plan id for the tenant.",
	"subscription_discount":   "Discount for the tenant's subscription (0-100).",
	"duration":                "Lifetime, e.g. 30d, 1y, or never.",
	"role":                    "Role name as listed by query_access(action: roles).",
	"user_id":                 "App user id from query_app_users.",
	"password":                "Password.",
	"email":                   "Email address.",
	"phone":                   "Phone number.",
	"username":                "Username.",
	"code":                    "Google OAuth code.",
	"state":                   "OAuth state from manage_app_user(action: google_oauth_state).",
	"id_token":                "Google id token.",
	"source_role":             "Existing role to copy.",
	"is_admin":                "True for an admin role.",
	"logic_executions":        "Function names this role or plan may run.",
	"api_permissions":         "Per-model permissions, e.g. {\"product\": [\"read\", \"create\"]}.",
	"token":                   "API key value or prefix as listed by query_access(action: api_keys).",
	"events":                  "Events that fire the webhook, e.g. [\"create\", \"update\", \"delete\"].",
	"url":                     "Target URL.",
	"enable":                  "True to enable.",
	"function":                "Function name.",
	"description":             "Description.",
	"trigger_type":            "How the function runs, e.g. http or event.",
	"update":                  "True to update an existing function.",
	"revision_id":             "Revision id from query_functions(action: revisions).",
	"trace_id":                "Trace id from a log entry.",
	"platform":                "Client platform, e.g. web, android or ios.",
	"input":                   "Settings to change as an object; read query_settings first to see the shape.",
	"client_runtime":          "Client runtime settings object; read query_settings(section: client_runtime) first.",
	"project_ids":             "Projects the member gets access to.",
	"make_admin":              "True to make the member a workspace admin.",
	"price_monthly":           "Monthly price.",
	"currency":                "Currency code, e.g. USD.",
	"quotas":                  "Plan quotas object.",
	"play_product_id":         "Google Play product id for the plan.",
	"play_base_plan_id":       "Google Play base plan id.",
	"paddle_price_id":         "Paddle price id for the plan.",
	"prices":                  "Prices per currency/period as an object.",
	"provider_products":       "Payment provider product ids as an object.",
}

// Enum values come from the engine's GraphQL enums so they never drift.
var gqlEnums = map[string]*graphql.Enum{
	"FIELD_TYPE_ENUM":      enums.FieldTypeEnum,
	"FIELD_SUB_TYPE_ENUM":  enums.FieldSubTypeEnum,
	"INPUT_TYPE_ENUM":      enums.InputTypeEnum,
	"RELATION_TYPE_ENUM":   enums.RelationTypeEnum,
	"CONNECTION_TYPE_ENUM": enums.ConnectionTypeEnum,
}

func enumValues(name string) []string {
	e, ok := gqlEnums[name]
	if !ok {
		return nil
	}
	out := []string{}
	for _, v := range e.Values() {
		out = append(out, v.Name)
	}
	sort.Strings(out)
	return out
}

// gqlVar is one variable definition parsed from an operation document.
type gqlVar struct {
	Name     string
	Type     string // named type
	List     bool
	Required bool
}

var opVarCache sync.Map

// opVars parses the variable definitions of an operation document.
func opVars(op string) ([]gqlVar, error) {
	if cached, ok := opVarCache.Load(op); ok {
		return cached.([]gqlVar), nil
	}
	query, ok := operations[op]
	if !ok {
		return nil, fmt.Errorf("unknown operation %s", op)
	}
	doc, err := parser.Parse(parser.ParseParams{Source: query})
	if err != nil {
		return nil, fmt.Errorf("operation %s does not parse: %w", op, err)
	}
	def, ok := doc.Definitions[0].(*ast.OperationDefinition)
	if !ok {
		return nil, fmt.Errorf("operation %s has no operation definition", op)
	}
	out := []gqlVar{}
	for _, v := range def.VariableDefinitions {
		gv := gqlVar{Name: v.Variable.Name.Value}
		t := v.Type
		if nn, ok := t.(*ast.NonNull); ok {
			gv.Required = true
			t = nn.Type
		}
		if l, ok := t.(*ast.List); ok {
			gv.List = true
			t = l.Type
			if nn, ok := t.(*ast.NonNull); ok {
				t = nn.Type
			}
		}
		if named, ok := t.(*ast.Named); ok {
			gv.Type = named.Name.Value
		}
		out = append(out, gv)
	}
	opVarCache.Store(op, out)
	return out, nil
}

func jsonType(gqlType string) string {
	switch gqlType {
	case "String", "ID":
		return "string"
	case "Int":
		return "integer"
	case "Float":
		return "number"
	case "Boolean":
		return "boolean"
	}
	if strings.HasSuffix(gqlType, "_ENUM") {
		return "string"
	}
	return "object"
}

// actionParams returns the params of one action: generated from its operation
// (renamed to public names) plus the action's own params, which win on name.
func actionParams(a ActionSpec) []Param {
	out := []Param{}
	seen := map[string]int{}
	if _, graph := operations[a.Op]; a.Op != "" && graph {
		vars, err := opVars(a.Op)
		if err == nil {
			for _, v := range vars {
				if _, fixed := a.Fixed[v.Name]; fixed {
					continue
				}
				name := v.Name
				if pub, ok := publicName[name]; ok {
					name = pub
				}
				p := Param{Name: name, GQLVar: v.Name, Required: v.Required, Description: paramDocs[name]}
				if scopeVars[v.Name] {
					p.FromScope = true
					p.Required = false
				}
				if v.List {
					p.Type = "array"
					p.Items = jsonType(v.Type)
				} else {
					p.Type = jsonType(v.Type)
				}
				if vals := enumValues(v.Type); len(vals) > 0 {
					p.Enum = vals
				}
				seen[name] = len(out)
				out = append(out, p)
			}
		}
	}
	for _, p := range a.Params {
		if i, ok := seen[p.Name]; ok {
			merged := out[i]
			if p.Description != "" {
				merged.Description = p.Description
			}
			if p.Type != "" {
				merged.Type = p.Type
			}
			if len(p.Enum) > 0 {
				merged.Enum = p.Enum
			}
			if p.Required {
				merged.Required = true
			}
			if p.Default != nil {
				merged.Default = p.Default
				merged.Required = false
			}
			out[i] = merged
			continue
		}
		seen[p.Name] = len(out)
		out = append(out, p)
	}
	return out
}

// visibleActions drops Pro-only actions in the open edition.
func (t ToolSpec) visibleActions(edition string) []ActionSpec {
	out := []ActionSpec{}
	for _, a := range t.Actions {
		if edition == "open" && a.ProOnly {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (t ToolSpec) hasActionArg() bool {
	return !(len(t.Actions) == 1 && t.Actions[0].Name == "")
}

func (t ToolSpec) action(name string) (ActionSpec, bool) {
	for _, a := range t.Actions {
		if a.Name == name {
			return a, true
		}
	}
	return ActionSpec{}, false
}

// destructive reports whether a call to this action needs confirm: true.
func (a ActionSpec) destructive() bool {
	if a.Destructive {
		return true
	}
	if a.Op != "" {
		return classify(a.Op) == accessDestructive
	}
	return false
}
