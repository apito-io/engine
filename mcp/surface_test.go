package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

var transportOps = map[string]bool{"list_media": true, "delete_media": true, "execute_function": true}

func TestEveryOperationParses(t *testing.T) {
	for name := range operations {
		if _, err := opVars(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSurfaceShape(t *testing.T) {
	if n := len(surface); n > 25 {
		t.Fatalf("surface has %d tools; keep it at 25 or fewer", n)
	}
	seen := map[string]bool{}
	for _, tool := range surface {
		if seen[tool.Name] {
			t.Fatalf("duplicate tool %s", tool.Name)
		}
		seen[tool.Name] = true
		if !strings.Contains(tool.Description, "Example") {
			t.Errorf("%s: description has no example", tool.Name)
		}
		if tool.Title == "" {
			t.Errorf("%s: no title", tool.Name)
		}
		if strings.HasPrefix(tool.Name, "query_") && tool.Kind != KindRead {
			t.Errorf("%s: query_ tools must be read", tool.Name)
		}
		if strings.HasPrefix(tool.Name, "manage_") && tool.Kind != KindWrite {
			t.Errorf("%s: manage_ tools must be write", tool.Name)
		}
		for _, a := range tool.Actions {
			if a.Op == "" && a.Local == "" {
				t.Errorf("%s.%s: no operation", tool.Name, a.Name)
			}
			if a.Op != "" {
				if _, ok := operations[a.Op]; !ok && !transportOps[a.Op] {
					t.Errorf("%s.%s: operation %s does not exist", tool.Name, a.Name, a.Op)
				}
				if tool.Kind == KindRead {
					if c := classify(a.Op); c == accessWrite || c == accessDestructive {
						t.Errorf("%s.%s: read tool runs write operation %s", tool.Name, a.Name, a.Op)
					}
				}
			}
			if tool.hasActionArg() && a.Summary == "" {
				t.Errorf("%s.%s: no summary", tool.Name, a.Name)
			}
			for _, p := range actionParams(a) {
				if p.Description == "" && !p.FromScope {
					t.Errorf("%s.%s: param %s has no description", tool.Name, a.Name, p.Name)
				}
				if p.Type == "" {
					t.Errorf("%s.%s: param %s has no type", tool.Name, a.Name, p.Name)
				}
			}
		}
	}
}

func TestSchemasAreStrictAndTyped(t *testing.T) {
	for _, tool := range surface {
		s := tool.inputSchema("pro")
		if s["additionalProperties"] != false {
			t.Errorf("%s: additionalProperties must be false", tool.Name)
		}
		props := s["properties"].(map[string]any)
		if tool.hasActionArg() {
			req, _ := s["required"].([]string)
			if len(req) == 0 || !contains(req, "action") {
				t.Errorf("%s: action must be required", tool.Name)
			}
			if _, ok := props["action"].(map[string]any)["enum"]; !ok {
				t.Errorf("%s: action has no enum", tool.Name)
			}
		}
		for name, raw := range props {
			p := raw.(map[string]any)
			if p["type"] == nil || p["description"] == "" {
				t.Errorf("%s.%s: untyped or undocumented", tool.Name, name)
			}
		}
	}
	add := findOrFail(t, "manage_field").inputSchema("pro")["properties"].(map[string]any)
	ft := add["field_type"].(map[string]any)
	if enum, _ := ft["enum"].([]string); !contains(enum, "text") || !contains(enum, "number") {
		t.Fatalf("field_type enum not generated from the engine: %v", ft["enum"])
	}
	if _, ok := add["model"]; !ok {
		t.Fatal("manage_field exposes model_name instead of model")
	}
}

func TestGrantAndEditionFiltering(t *testing.T) {
	pro := &Handler{opt: Options{Edition: "pro"}}
	open := &Handler{opt: Options{Edition: "open"}}
	read := names(pro.surfaceList(AccessRecord{}))
	write := names(pro.surfaceList(AccessRecord{AllowWrite: true}))
	if len(write) != len(surface) {
		t.Fatalf("write grant sees %d of %d tools", len(write), len(surface))
	}
	for _, n := range read {
		if strings.HasPrefix(n, "manage_") {
			t.Fatalf("read grant sees %s", n)
		}
	}
	if len(read) > 15 {
		t.Fatalf("read grant sees %d tools", len(read))
	}
	for _, n := range names(open.surfaceList(AccessRecord{AllowWrite: true})) {
		if n == "query_logs" || n == "query_tenants" || n == "manage_tenant" {
			t.Fatalf("open edition sees Pro tool %s", n)
		}
	}
	hist := findOrFail(t, "query_schema_history").inputSchema("open")["properties"].(map[string]any)["action"].(map[string]any)["enum"].([]string)
	if contains(hist, "diff") {
		t.Fatal("open edition sees Pro action diff")
	}
}

func TestResolveCallValidation(t *testing.T) {
	field := findOrFail(t, "manage_field")
	_, _, e := resolveCall(field, "pro", map[string]any{"action": "add", "model": "product", "field_label": "Price"})
	if e == nil || !strings.Contains(e.Error, "missing field_type") || e.Example == nil {
		t.Fatalf("missing param error = %+v", e)
	}
	_, _, e = resolveCall(field, "pro", map[string]any{"action": "add", "model_name": "product", "field_label": "Price", "field_type": "text"})
	if e == nil || !strings.Contains(e.Error, `no parameter "model_name"`) || len(e.ValidParams) == 0 {
		t.Fatalf("unknown param error = %+v", e)
	}
	_, _, e = resolveCall(field, "pro", map[string]any{"action": "ad", "model": "p"})
	if e == nil || !strings.Contains(e.Fix, `"add"`) {
		t.Fatalf("typo action error = %+v", e)
	}
	act, args, e := resolveCall(field, "pro", map[string]any{"action": "add", "model": "product", "field_label": "Price", "field_type": "NUMBER", "serial": "3"})
	if e != nil {
		t.Fatalf("valid call refused: %+v", e)
	}
	if args["field_type"] != "number" || args["serial"] != 3 {
		t.Fatalf("coercion: %+v", args)
	}
	vars := gqlVariables(act, args, "p1", "")
	if vars["model_name"] != "product" || vars["field_label"] != "Price" {
		t.Fatalf("variables not mapped to engine names: %+v", vars)
	}
	_, _, e = resolveCall(field, "pro", map[string]any{"action": "add", "model": "p", "field_label": "x", "field_type": "colour"})
	if e == nil || len(e.ValidValues) == 0 {
		t.Fatalf("enum error = %+v", e)
	}
}

func TestScopeVarsComeFromSession(t *testing.T) {
	users := findOrFail(t, "query_app_users")
	act, args, e := resolveCall(users, "pro", map[string]any{"action": "search", "q": "rahim"})
	if e != nil {
		t.Fatalf("project_id must not be asked from the model: %+v", e)
	}
	vars := gqlVariables(act, args, "p9", "t1")
	if vars["project_id"] != "p9" || vars["tenant_id"] != "t1" {
		t.Fatalf("scope not applied: %+v", vars)
	}
}

func TestScopeKeyIsPerSession(t *testing.T) {
	a := AccessRecord{InternalToken: "apt_shared", ClientID: "c", Resource: "r"}
	if scopeKey(a, "s1") == scopeKey(a, "s2") {
		t.Fatal("two MCP sessions on one token must not share the selected project")
	}
	if scopeKey(a, "") != scopeKey(a, "  ") {
		t.Fatal("clients without a session fall back to the token scope")
	}
	b := AccessRecord{InternalToken: "apt_other", ClientID: "c", Resource: "r"}
	if scopeKey(a, "s1") == scopeKey(b, "s1") {
		t.Fatal("a session id must not cross tokens")
	}
}

func TestLegacyNamesPointToReplacement(t *testing.T) {
	for _, old := range Catalog() {
		if old.Name == "upload_media_from_url" {
			continue // not offered until the engine can fetch URLs safely
		}
		if _, ok := legacyReplacement(old.Name); !ok {
			t.Errorf("old tool %s has no replacement hint", old.Name)
		}
	}
}

func TestShapeResult(t *testing.T) {
	v, e := shapeResult(json.RawMessage(`{"data":{"schemaPreview":"{\"models\":[]}"}}`))
	if e != nil || v.(map[string]any)["models"] == nil {
		t.Fatalf("json-string scalar not decoded: %v %v", v, e)
	}
	_, e = shapeResult(json.RawMessage(`{"errors":[{"message":"stage schema mutation: a field with identifier \"code\" already exists in draft"}]}`))
	if e == nil || !strings.Contains(e.Fix, "already staged") {
		t.Fatalf("engine hint: %+v", e)
	}
}

func findOrFail(t *testing.T, name string) ToolSpec {
	t.Helper()
	tool, ok := findSurfaceTool(name)
	if !ok {
		t.Fatalf("no tool %s", name)
	}
	return tool
}

func names(list []map[string]any) []string {
	out := []string{}
	for _, m := range list {
		out = append(out, m["name"].(string))
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

type meSystem struct{ body string }

func (m meSystem) GraphQL(context.Context, string, string, string, string, map[string]any) (json.RawMessage, error) {
	return nil, nil
}
func (m meSystem) REST(context.Context, string, string, string, []byte) (int, json.RawMessage, error) {
	return 200, json.RawMessage(m.body), nil
}

func TestExchangeGrantsWriteOnlyForWritePresets(t *testing.T) {
	e := echo.New()
	c := e.NewContext(httptest.NewRequest(http.MethodPost, "/", nil), httptest.NewRecorder())
	adv := &Handler{opt: Options{System: meSystem{`{"code":200,"token":{"preset":"mcp_advanced"}}`}}}
	if !adv.subjectAllowsWrite(c, "apt_x") {
		t.Fatal("mcp_advanced token did not get write")
	}
	asst := &Handler{opt: Options{System: meSystem{`{"code":200,"token":{"preset":"mcp_assistant"}}`}}}
	if asst.subjectAllowsWrite(c, "apt_x") {
		t.Fatal("mcp_assistant token got write")
	}
}

// relSystem answers projectModelsInfo with fixed connections and records the
// connection filter sent to getModelData.
type relSystem struct{ conn map[string]any }

func (r *relSystem) GraphQL(_ context.Context, _, _, _, query string, vars map[string]any) (json.RawMessage, error) {
	if strings.Contains(query, "projectModelsInfo") {
		switch vars["model_name"] {
		case "order":
			return json.RawMessage(`{"data":{"projectModelsInfo":[{"name":"order","connections":[{"model":"customer","relation":"has_one","known_as":""}]}]}}`), nil
		case "customer":
			return json.RawMessage(`{"data":{"projectModelsInfo":[{"name":"customer","connections":[{"model":"order","relation":"has_many","known_as":""}]}]}}`), nil
		}
		return json.RawMessage(`{"data":{"projectModelsInfo":[]}}`), nil
	}
	r.conn, _ = vars["connection"].(map[string]any)
	return json.RawMessage(`{"data":{"getModelData":{"count":1,"results":[{"id":"c1","data":{"name":"Alice"}}]}}}`), nil
}
func (r *relSystem) REST(context.Context, string, string, string, []byte) (int, json.RawMessage, error) {
	return 404, nil, nil
}

func TestRelatedDataBuildsForwardConnection(t *testing.T) {
	sys := &relSystem{}
	h := &Handler{opt: Options{System: sys}}
	ctx := context.Background()
	for _, tc := range []struct{ from, related, relType string }{
		{"order", "customer", "has_one"},
		{"customer", "order", "has_many"},
	} {
		out, e := h.relatedData(ctx, map[string]any{"model": tc.from, "id": "x1", "related": tc.related}, "p", "", "t")
		if e != nil {
			t.Fatalf("%s→%s: %v", tc.from, tc.related, e.Error)
		}
		c := sys.conn
		if c["model"] != tc.related || c["to_model"] != tc.from || c["relation_type"] != tc.relType || c["connection_type"] != "forward" || c["_id"] != "x1" {
			t.Fatalf("%s→%s connection = %#v", tc.from, tc.related, c)
		}
		if m, _ := out.(map[string]any); m["relation"] == nil {
			t.Fatalf("no relation label in %#v", out)
		}
	}
	_, e := h.relatedData(ctx, map[string]any{"model": "order", "id": "x1", "related": "supplier"}, "p", "", "t")
	if e == nil || len(e.ValidValues) != 1 || e.ValidValues[0] != "customer" {
		t.Fatalf("unknown relation error = %#v", e)
	}
	if _, e := h.relatedData(ctx, map[string]any{"model": "nope", "id": "x1", "related": "order"}, "p", "", "t"); e == nil {
		t.Fatal("unknown model accepted")
	}
}
