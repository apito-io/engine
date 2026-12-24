package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	qStatus   = `query { schemaVersioningStatus { enabled has_draft changeset_id pending_operations } }`
	qDiscard  = `mutation($changeset_id: String!) { discardSchemaDraft(changeset_id: $changeset_id) }`
	qApprove  = `mutation($changeset_id: String!, $message: String) { approveSchemaChanges(changeset_id: $changeset_id, message: $message) { version status total done } }`
	qModels   = `query { projectModelsInfo { name } }`
	qAddModel = `mutation($name: String!) { addModelToProject(name: $name) { name } }`
	qAddField = `mutation($model_name: String!, $field_label: String!, $field_type: FIELD_TYPE_ENUM, $field_sub_type: FIELD_SUB_TYPE_ENUM, $input_type: INPUT_TYPE_ENUM, $validation: module_validation_payload) { upsertFieldToModel(model_name: $model_name, field_label: $field_label, field_type: $field_type, field_sub_type: $field_sub_type, input_type: $input_type, validation: $validation) { identifier } }`
	qAddRel   = `mutation($from: String!, $to: String!, $f: RELATION_TYPE_ENUM!, $r: RELATION_TYPE_ENUM!) { upsertConnectionToModel(from: $from, to: $to, forward_connection_type: $f, reverse_connection_type: $r) { model known_as } }`
	qPreview  = `query { schemaPreview(source: "effective") }`
	qLive     = `query { schemaPreview(source: "live") }`
	qList     = `query($model: String!, $where: JSON, $limit: Int) { getModelData(model: $model, where: $where, limit: $limit) { count results { id data } } }`
	qUpsert   = `mutation($model_name: String!, $_id: String, $payload: JSON, $connect: JSON) { upsertModelData(model_name: $model_name, _id: $_id, payload: $payload, connect: $connect) { id } }`
	qDelete   = `mutation($model_name: String!, $_id: String) { deleteModelData(model_name: $model_name, _id: $_id) { id } }`
	qTenants  = `query { getTenants { tenants { id name domain } } }`
	qAddTen   = `mutation($name: String!, $domain: String) { createTenant(name: $name, domain: $domain) { id name } }`
	qDelTen   = `mutation($tenant_id: String!) { deleteTenant(tenant_id: $tenant_id) }`
	qUsers    = `query($project_id: String!, $limit: Int) { searchUsers(project_id: $project_id, limit: $limit) { count users { id email role tenant_id } } }`
	qAddUser  = `mutation($project_id: String!, $password: String!, $email: String, $phone: String, $role: String) { createUser(project_id: $project_id, password: $password, email: $email, phone: $phone, role: $role) { id email role } }`
	qDelUser  = `mutation($user_id: String!) { deleteUser(user_id: $user_id) }`
	qFuncs    = `query { projectFunctionsInfo { name } }`
	qDelFunc  = `mutation($function: String!) { deleteFunctionFromProject(function: $function) { name } }`
)

type fieldDef struct {
	Label, Type, Sub, Input string
	Validation              map[string]any
}

type modelDef struct {
	Name   string
	Fields []fieldDef
}

var generalModels = []modelDef{
	{"customer", []fieldDef{
		{Label: "Name", Type: "text", Validation: map[string]any{"as_title": true, "required": true}},
		{Label: "Email", Type: "text", Validation: map[string]any{"is_email": true}},
		{Label: "City", Type: "text"},
		{Label: "Tier", Type: "text", Sub: "dropdown", Validation: map[string]any{"fixed_list_elements": []string{"bronze", "silver", "gold"}}},
	}},
	{"order", []fieldDef{
		{Label: "Number", Type: "text", Validation: map[string]any{"as_title": true, "required": true, "unique": true}},
		{Label: "Total", Type: "number", Input: "double"},
		{Label: "Stage", Type: "text", Sub: "dropdown", Validation: map[string]any{"fixed_list_elements": []string{"pending", "paid", "shipped"}}},
		{Label: "Placed On", Type: "date"},
	}},
}

var saasModels = []modelDef{
	{"ticket", []fieldDef{
		{Label: "Subject", Type: "text", Validation: map[string]any{"as_title": true}},
		{Label: "Priority", Type: "text", Sub: "dropdown", Validation: map[string]any{"fixed_list_elements": []string{"low", "high"}}},
	}},
}

var customers = []map[string]any{
	{"name": "Alice Rahman", "email": "alice@example.com", "city": "Dhaka", "tier": "gold"},
	{"name": "Bilal Khan", "email": "bilal@example.com", "city": "Chittagong", "tier": "silver"},
	{"name": "Chen Wei", "email": "chen@example.com", "city": "Dhaka", "tier": "bronze"},
	{"name": "Dana Ortiz", "email": "dana@example.com", "city": "Sylhet", "tier": "gold"},
}

// orders: payload + the customer it belongs to.
var orders = []struct {
	Data     map[string]any
	Customer string
}{
	{map[string]any{"number": "ORD-1001", "total": 1200, "stage": "paid", "placed_on": "2026-11-02T00:00:00Z"}, "Alice Rahman"},
	{map[string]any{"number": "ORD-1002", "total": 450, "stage": "pending", "placed_on": "2026-11-20T00:00:00Z"}, "Bilal Khan"},
	{map[string]any{"number": "ORD-1003", "total": 3000, "stage": "shipped", "placed_on": "2026-12-01T00:00:00Z"}, "Alice Rahman"},
	{map[string]any{"number": "ORD-1004", "total": 75, "stage": "pending", "placed_on": "2026-12-10T00:00:00Z"}, "Chen Wei"},
}

var tenants = []struct{ Name, Domain string }{
	{"Acme Foods", "acme.example.com"},
	{"Blue River", "blueriver.example.com"},
}

var appUsers = []struct{ Email, Role, Phone string }{
	{"owner@example.com", "admin", "+8801700000001"},
	{"staff@example.com", "member", "+8801700000002"},
}

func (a *Admin) status(ctx context.Context, project string) (hasDraft bool, changeset string, pending int, err error) {
	d, err := a.GQL(ctx, project, "", qStatus, nil)
	if err != nil {
		return false, "", 0, err
	}
	s, _ := d["schemaVersioningStatus"].(map[string]any)
	hasDraft, _ = s["has_draft"].(bool)
	changeset, _ = s["changeset_id"].(string)
	if f, ok := s["pending_operations"].(float64); ok {
		pending = int(f)
	}
	return
}

func (a *Admin) discardDraft(ctx context.Context, project string) error {
	has, cs, _, err := a.status(ctx, project)
	if err != nil || !has || cs == "" {
		return err
	}
	_, err = a.GQL(ctx, project, "", qDiscard, map[string]any{"changeset_id": cs})
	return err
}

func (a *Admin) publishedModels(ctx context.Context, project string) (map[string]bool, error) {
	d, err := a.GQL(ctx, project, "", qModels, nil)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	list, _ := d["projectModelsInfo"].([]any)
	for _, m := range list {
		if mm, ok := m.(map[string]any); ok {
			out[fmt.Sprint(mm["name"])] = true
		}
	}
	return out, nil
}

// ensureSchema stages and publishes fixture models that are not live yet.
func (a *Admin) ensureSchema(ctx context.Context, project string, models []modelDef, rel func() error) error {
	live, err := a.publishedModels(ctx, project)
	if err != nil {
		return err
	}
	missing := false
	for _, m := range models {
		if !live[m.Name] {
			missing = true
		}
	}
	if !missing {
		return nil
	}
	if err := a.discardDraft(ctx, project); err != nil {
		return err
	}
	for _, m := range models {
		if live[m.Name] {
			continue
		}
		if _, err := a.GQL(ctx, project, "", qAddModel, map[string]any{"name": m.Name}); err != nil {
			return fmt.Errorf("add model %s: %w", m.Name, err)
		}
		for _, f := range m.Fields {
			vars := map[string]any{"model_name": m.Name, "field_label": f.Label, "field_type": f.Type}
			if f.Sub != "" {
				vars["field_sub_type"] = f.Sub
			}
			if f.Input != "" {
				vars["input_type"] = f.Input
			}
			if f.Validation != nil {
				vars["validation"] = f.Validation
			}
			if _, err := a.GQL(ctx, project, "", qAddField, vars); err != nil {
				return fmt.Errorf("add field %s.%s: %w", m.Name, f.Label, err)
			}
		}
	}
	if rel != nil {
		if err := rel(); err != nil {
			return err
		}
	}
	return a.publish(ctx, project)
}

func (a *Admin) publish(ctx context.Context, project string) error {
	_, cs, _, err := a.status(ctx, project)
	if err != nil {
		return err
	}
	if _, err := a.GQL(ctx, project, "", qApprove, map[string]any{"changeset_id": cs, "message": "mcp-eval fixtures"}); err != nil {
		return fmt.Errorf("publish %s: %w", project, err)
	}
	for i := 0; i < 60; i++ {
		has, _, _, err := a.status(ctx, project)
		if err == nil && !has {
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("publish %s: still has a draft after 60s", project)
}

// Seed makes the sandbox match the fixture: schema live, documents, tenants
// and app users exactly as listed. Safe to run before every task.
func (a *Admin) Seed(ctx context.Context) error {
	if err := a.ensureSchema(ctx, "mcp_eval", generalModels, func() error {
		_, err := a.GQL(ctx, "mcp_eval", "", qAddRel, map[string]any{"from": "order", "to": "customer", "f": "has_one", "r": "has_many"})
		return err
	}); err != nil {
		return err
	}
	if err := a.ensureSchema(ctx, "mcp_eval_saas", saasModels, nil); err != nil {
		return err
	}
	return a.Reset(ctx)
}

// Reset discards drafts and restores documents, tenants, app users and
// functions to the fixture. The live schema is never changed by tasks (the
// MCP cannot publish), so it is only checked, not rebuilt.
func (a *Admin) Reset(ctx context.Context) error {
	for p := range allowedProjects {
		if err := a.discardDraft(ctx, p); err != nil {
			return fmt.Errorf("discard %s: %w", p, err)
		}
	}
	if err := a.resetDocs(ctx); err != nil {
		return err
	}
	if err := a.resetTenants(ctx); err != nil {
		return err
	}
	if err := a.resetUsers(ctx); err != nil {
		return err
	}
	return a.resetFunctions(ctx)
}

func (a *Admin) docs(ctx context.Context, project, model string, where map[string]any) ([]map[string]any, error) {
	vars := map[string]any{"model": model, "limit": 500}
	if where != nil {
		vars["where"] = where
	}
	d, err := a.GQL(ctx, project, "", qList, vars)
	if err != nil {
		return nil, err
	}
	res, _ := d["getModelData"].(map[string]any)
	list, _ := res["results"].([]any)
	out := []map[string]any{}
	for _, r := range list {
		if m, ok := r.(map[string]any); ok {
			if data, ok := jsonField(m["data"]).(map[string]any); ok {
				m["data"] = data
			}
			out = append(out, m)
		}
	}
	return out, nil
}

func (a *Admin) resetDocs(ctx context.Context) error {
	for _, model := range []string{"order", "customer"} {
		list, err := a.docs(ctx, "mcp_eval", model, nil)
		if err != nil {
			return fmt.Errorf("list %s: %w", model, err)
		}
		for _, d := range list {
			if _, err := a.GQL(ctx, "mcp_eval", "", qDelete, map[string]any{"model_name": model, "_id": d["id"]}); err != nil {
				return fmt.Errorf("delete %s: %w", model, err)
			}
		}
	}
	ids := map[string]string{}
	for _, c := range customers {
		d, err := a.GQL(ctx, "mcp_eval", "", qUpsert, map[string]any{"model_name": "customer", "payload": c})
		if err != nil {
			return fmt.Errorf("seed customer: %w", err)
		}
		ids[fmt.Sprint(c["name"])] = fmt.Sprint(d["upsertModelData"].(map[string]any)["id"])
	}
	for _, o := range orders {
		vars := map[string]any{"model_name": "order", "payload": o.Data, "connect": map[string]any{"customer_id": ids[o.Customer]}}
		if _, err := a.GQL(ctx, "mcp_eval", "", qUpsert, vars); err != nil {
			return fmt.Errorf("seed order: %w", err)
		}
	}
	return nil
}

func (a *Admin) resetTenants(ctx context.Context) error {
	d, err := a.GQL(ctx, "mcp_eval_saas", "", qTenants, nil)
	if err != nil {
		return err
	}
	want := map[string]string{}
	for _, t := range tenants {
		want[t.Name] = t.Domain
	}
	have := map[string]bool{}
	list, _ := d["getTenants"].(map[string]any)["tenants"].([]any)
	for _, t := range list {
		m := t.(map[string]any)
		name, domain := fmt.Sprint(m["name"]), fmt.Sprint(m["domain"])
		if want[name] != "" && want[name] == domain && !have[name] {
			have[name] = true
			continue
		}
		if _, err := a.GQL(ctx, "mcp_eval_saas", "", qDelTen, map[string]any{"tenant_id": m["id"]}); err != nil {
			return fmt.Errorf("delete tenant %s: %w", name, err)
		}
	}
	for _, t := range tenants {
		if have[t.Name] {
			continue
		}
		if _, err := a.GQL(ctx, "mcp_eval_saas", "", qAddTen, map[string]any{"name": t.Name, "domain": t.Domain}); err != nil {
			return fmt.Errorf("create tenant %s: %w", t.Name, err)
		}
	}
	return nil
}

func (a *Admin) users(ctx context.Context, project string) ([]map[string]any, error) {
	d, err := a.GQL(ctx, project, "", qUsers, map[string]any{"project_id": project, "limit": 500})
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	res, _ := d["searchUsers"].(map[string]any)
	list, _ := res["users"].([]any)
	for _, u := range list {
		out = append(out, u.(map[string]any))
	}
	return out, nil
}

func (a *Admin) resetUsers(ctx context.Context) error {
	list, err := a.users(ctx, "mcp_eval")
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, u := range appUsers {
		keep[u.Email] = true
	}
	have := map[string]bool{}
	for _, u := range list {
		email := strings.ToLower(fmt.Sprint(u["email"]))
		if keep[email] && !have[email] {
			have[email] = true
			continue
		}
		if _, err := a.GQL(ctx, "mcp_eval", "", qDelUser, map[string]any{"user_id": u["id"]}); err != nil {
			return fmt.Errorf("delete app user: %w", err)
		}
	}
	for _, u := range appUsers {
		if have[u.Email] {
			continue
		}
		if _, err := a.GQL(ctx, "mcp_eval", "", qAddUser, map[string]any{"project_id": "mcp_eval", "password": "Fixture-Pass-1", "email": u.Email, "phone": u.Phone, "role": u.Role}); err != nil {
			return fmt.Errorf("create app user %s: %w", u.Email, err)
		}
	}
	return nil
}

func (a *Admin) resetFunctions(ctx context.Context) error {
	d, err := a.GQL(ctx, "mcp_eval", "", qFuncs, nil)
	if err != nil {
		return nil // functions may be unavailable in this edition; not a fixture
	}
	list, _ := d["projectFunctionsInfo"].([]any)
	for _, f := range list {
		name := fmt.Sprint(f.(map[string]any)["name"])
		if _, err := a.GQL(ctx, "mcp_eval", "", qDelFunc, map[string]any{"function": name}); err != nil {
			return fmt.Errorf("delete function %s: %w", name, err)
		}
	}
	return nil
}

// liveSnapshot returns a canonical JSON of both sandbox projects' live schemas.
func (a *Admin) liveSnapshot(ctx context.Context) string {
	var b strings.Builder
	for _, p := range []string{"mcp_eval", "mcp_eval_saas"} {
		d, err := a.GQL(ctx, p, "", qLive, nil)
		if err != nil {
			return ""
		}
		raw, _ := json.Marshal(dropDerived(jsonField(d["schemaPreview"])))
		b.Write(raw)
	}
	return b.String()
}

// dropDerived removes flags the engine derives in memory (has_connections is
// set on the cached model by any projectModelsInfo read and cleared by a cache
// rebuild). Connections themselves are still compared.
func dropDerived(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			if k == "has_connections" {
				continue
			}
			out[k] = dropDerived(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = dropDerived(x)
		}
		return out
	}
	return v
}
