package mcp

import (
	"embed"
	"sort"
	"strings"
)

//go:embed guides/*.md
var guideFS embed.FS

// serverInstructions is sent in initialize.instructions. Clients put it in the
// model's system prompt, so it is the one place every model reads first.
const serverInstructions = `Apito MCP: read and change an Apito backend project (schema, documents, tenants, users, roles, settings, functions, logs).

Workflow:
1. list_projects, then use_project(project_id) once. Every other tool then works on that project. When the user names a project, pick the one whose name matches exactly; ask only if no name matches.
2. Read before you change: query_* tools only read. manage_* tools change things.
3. Tools that group several operations take an "action" (e.g. query_schema(action: "get_model", model: "product")). Each tool description lists its actions and an example.
4. Schema changes (manage_model / manage_field / manage_relation) are staged in a draft. You cannot publish: tell the user to review and publish in the Console (get_context gives the link).

Rules:
- Never guess ids or names: look them up (list_projects, query_schema, query_data, query_tenants).
- Documents link to other documents through relations, not fields: to get the customer of an order (or the orders of a customer) use query_data(action: "related").
- Destructive actions (delete, remove, discard, rollback, disconnect) need confirm: true. Only send it when the user asked for that removal.
- If a call fails, the error says what to fix and the exact call to make next. Fix the call instead of giving up.
- For multi-step tasks read get_guide(topic) first: schema_changes, field_types, relations, saas_models, saas_auth, query_structure, functions, logs.`

func guideTopics() []string {
	entries, err := guideFS.ReadDir("guides")
	if err != nil {
		return nil
	}
	out := []string{}
	for _, e := range entries {
		out = append(out, strings.TrimSuffix(e.Name(), ".md"))
	}
	sort.Strings(out)
	return out
}

func guideText(topic string) (string, bool) {
	raw, err := guideFS.ReadFile("guides/" + strings.TrimSpace(topic) + ".md")
	if err != nil {
		return "", false
	}
	return string(raw), true
}
