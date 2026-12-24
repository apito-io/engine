package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
)

const scopeTTL = 8 * time.Hour

// Protocol versions this server can speak; the client's choice wins when listed.
var supportedProtocols = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

func negotiateProtocol(params json.RawMessage) string {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &p)
	for _, v := range supportedProtocols {
		if v == p.ProtocolVersion {
			return v
		}
	}
	return mcpProtocol
}

func (h *Handler) initializeResult(params json.RawMessage) map[string]any {
	version := "2.0.0"
	if h.opt.Config != nil && strings.TrimSpace(h.opt.Config.EngineVersion) != "" {
		version = h.opt.Config.EngineVersion
	}
	return map[string]any{
		"protocolVersion": negotiateProtocol(params),
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": "apito-mcp", "title": "Apito", "version": version},
		"instructions":    serverInstructions,
	}
}

// surfaceList is tools/list for the remote surface: grant- and edition-filtered.
func (h *Handler) surfaceList(access AccessRecord) []map[string]any {
	out := []map[string]any{}
	for _, t := range surface {
		if !h.toolVisible(t, access) {
			continue
		}
		out = append(out, map[string]any{
			"name":        t.Name,
			"title":       t.Title,
			"description": t.Description,
			"inputSchema": t.inputSchema(h.opt.Edition),
			"annotations": map[string]any{
				"title":           t.Title,
				"readOnlyHint":    t.Kind != KindWrite,
				"destructiveHint": t.Kind == KindWrite && t.anyDestructive(),
				"idempotentHint":  t.Kind != KindWrite || t.Idempotent,
				"openWorldHint":   false,
			},
		})
	}
	return out
}

func (h *Handler) toolVisible(t ToolSpec, access AccessRecord) bool {
	if h.opt.Edition == "open" && t.ProOnly {
		return false
	}
	if t.Kind == KindWrite && !access.AllowWrite {
		return false
	}
	return len(t.visibleActions(h.opt.Edition)) > 0
}

func (t ToolSpec) anyDestructive() bool {
	for _, a := range t.Actions {
		if a.destructive() {
			return true
		}
	}
	return false
}

// inputSchema is one flat JSON schema: action enum plus the union of every
// action's params, each saying which actions use it.
func (t ToolSpec) inputSchema(edition string) map[string]any {
	actions := t.visibleActions(edition)
	props := map[string]any{}
	required := []string{}
	type agg struct {
		p       Param
		actions []string
		reqIn   int
	}
	all := map[string]*agg{}
	order := []string{}
	for _, a := range actions {
		for _, p := range actionParams(a) {
			if p.FromScope {
				continue
			}
			g, ok := all[p.Name]
			if !ok {
				g = &agg{p: p}
				all[p.Name] = g
				order = append(order, p.Name)
			}
			g.actions = append(g.actions, a.Name)
			if p.Required {
				g.reqIn++
			}
		}
	}
	if t.hasActionArg() {
		lines := []string{}
		for _, a := range actions {
			lines = append(lines, a.Name+": "+a.Summary)
		}
		props["action"] = map[string]any{"type": "string", "enum": actionNames(actions), "description": "What to do. " + strings.Join(lines, " | ")}
		required = append(required, "action")
	}
	for _, name := range order {
		g := all[name]
		desc := g.p.Description
		if desc == "" {
			desc = strings.ReplaceAll(name, "_", " ") + "."
		}
		if t.hasActionArg() && len(g.actions) < len(actions) {
			usage := "Used by: " + strings.Join(g.actions, ", ")
			if g.reqIn > 0 {
				usage += " (required for " + strings.Join(requiredIn(actions, name), ", ") + ")"
			}
			desc += " " + usage + "."
		} else if g.reqIn == len(actions) {
			required = append(required, name)
		}
		prop := map[string]any{"type": g.p.Type, "description": desc}
		if g.p.Type == "array" {
			items := g.p.Items
			if items == "" || items == "object" {
				prop["items"] = map[string]any{}
			} else {
				prop["items"] = map[string]any{"type": items}
			}
		}
		if len(g.p.Enum) > 0 {
			prop["enum"] = g.p.Enum
		}
		if g.p.Default != nil {
			prop["default"] = g.p.Default
		}
		props[name] = prop
	}
	if t.anyDestructive() {
		props["confirm"] = commonArgs["confirm"].schemaProp()
		if t.Name == "manage_model" {
			props["acknowledge_permanent_deletion"] = commonArgs["acknowledge_permanent_deletion"].schemaProp()
		}
	}
	if t.Kind != KindScope && t.Name != "list_projects" && t.Name != "get_guide" {
		if _, ok := props["project_id"]; !ok {
			props["project_id"] = map[string]any{"type": "string", "description": "Optional: overrides the project chosen with use_project for this call."}
		}
		if _, ok := props["tenant_id"]; !ok && t.Name != "get_context" {
			props["tenant_id"] = map[string]any{"type": "string", "description": paramDocs["tenant_id"]}
		}
	}
	sort.Strings(required)
	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func (p Param) schemaProp() map[string]any {
	return map[string]any{"type": p.Type, "description": p.Description}
}

func requiredIn(actions []ActionSpec, name string) []string {
	out := []string{}
	for _, a := range actions {
		for _, p := range actionParams(a) {
			if p.Name == name && p.Required {
				out = append(out, a.Name)
			}
		}
	}
	return out
}

func findSurfaceTool(name string) (ToolSpec, bool) {
	for _, t := range surface {
		if t.Name == name {
			return t, true
		}
	}
	return ToolSpec{}, false
}

// scopeKey identifies a grant across access-token refreshes.
// scopeKey keys the selected project per grant and, when the client keeps an
// MCP session (Mcp-Session-Id), per session: two windows sharing one token
// can work on different projects without overwriting each other.
func scopeKey(access AccessRecord, session string) string {
	base := access.ClientID + "|" + access.UserID + "|" + access.Resource
	if access.InternalToken != "" {
		base = access.InternalToken
	}
	if session = strings.TrimSpace(session); session != "" {
		base += "|session:" + session
	}
	return tokenHash(base)
}

// callSurface runs one tools/call on the remote surface. Every failure is a
// tool result with isError so the model sees the message and the fix.
func (h *Handler) callSurface(c echo.Context, req jsonRPC, access AccessRecord) jsonRPC {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	_ = json.Unmarshal(req.Params, &params)
	ctx := c.Request().Context()
	t, exists := findSurfaceTool(params.Name)
	if !exists || !h.toolVisible(t, access) {
		var e *toolErr
		switch {
		case exists && t.Kind == KindWrite && !access.AllowWrite:
			e = &toolErr{Error: params.Name + " changes data, and this connection was approved read-only.", Fix: "Ask the user to reconnect with write access (MCP advanced) in the Console."}
		case exists:
			e = &toolErr{Error: params.Name + " is not available in this edition of Apito."}
		default:
			e = &toolErr{Error: fmt.Sprintf("unknown tool %q.", params.Name), Fix: "Call tools/list to see the available tools."}
			if repl, ok := legacyReplacement(params.Name); ok {
				e.Fix = "This tool was replaced: use " + repl + "."
			}
		}
		h.audit(ctx, AuditEvent{RequestID: fmt.Sprint(req.ID), Tool: params.Name, Transport: "http", Edition: h.opt.Edition, Error: e.Error})
		return toolJSONError(req.ID, e)
	}
	act, args, verr := resolveCall(t, h.opt.Edition, params.Arguments)
	scopeID := scopeKey(access, c.Request().Header.Get("Mcp-Session-Id"))
	scope, _ := h.store.Scope(scopeID)
	projectID := firstNonEmpty(str(params.Arguments["project_id"]), scope.ProjectID)
	tenantID := firstNonEmpty(str(params.Arguments["tenant_id"]), scope.TenantID)
	audit := AuditEvent{RequestID: fmt.Sprint(req.ID), Tool: t.Name, Action: act.Name, Transport: "http", Edition: h.opt.Edition, ProjectID: projectID, TenantID: tenantID}
	finish := func(payload any, e *toolErr) jsonRPC {
		if e != nil {
			audit.Error = e.Error
			h.audit(ctx, audit)
			return toolJSONError(req.ID, e)
		}
		audit.ScopeOK = true
		h.audit(ctx, audit)
		return toolJSON(req.ID, payload)
	}
	if verr != nil {
		return finish(nil, verr)
	}
	if act.destructive() && args["confirm"] != true {
		return finish(nil, &toolErr{Error: fmt.Sprintf("%s(action: %q) removes or overwrites data and needs confirm: true.", t.Name, act.Name),
			Fix: "Only if the user asked for this removal, repeat the call with confirm: true.", Example: exampleFor(t, act)})
	}
	if act.Op == "delete_model" && args["acknowledge_permanent_deletion"] != true {
		return finish(nil, &toolErr{Error: "Deleting a model removes it and all its documents after publish; acknowledge_permanent_deletion: true is required.",
			Fix: "Only if the user explicitly asked to delete this model, repeat with confirm: true and acknowledge_permanent_deletion: true."})
	}
	if act.Local != "" {
		payload, e := h.runLocal(ctx, act.Local, args, access, scopeID, projectID, tenantID)
		return finish(payload, e)
	}
	if projectID == "" && t.Name != "list_projects" {
		return finish(nil, &toolErr{Error: "No project selected.", Fix: "Call list_projects, then use_project(project_id). Then repeat this call."})
	}
	if act.Op == "discard_schema_draft" {
		if _, ok := args["changeset_id"]; !ok {
			status, e := h.runOp(ctx, "get_schema_versioning_status", map[string]any{}, projectID, tenantID, access.InternalToken)
			if e != nil {
				return finish(nil, e)
			}
			id := ""
			if m, ok := status.(map[string]any); ok {
				id = str(m["changeset_id"])
			}
			if id == "" {
				return finish(map[string]any{"discarded": false, "message": "There is no schema draft to discard."}, nil)
			}
			args["changeset_id"] = id
		}
	}
	vars := gqlVariables(act, args, projectID, tenantID)
	payload, e := h.runOp(ctx, act.Op, vars, projectID, tenantID, access.InternalToken)
	if e != nil {
		return finish(nil, e)
	}
	return finish(h.withNext(ctx, t, act, payload, args, projectID, tenantID, access), nil)
}

// runOp executes one engine operation and shapes the response.
func (h *Handler) runOp(ctx context.Context, op string, vars map[string]any, projectID, tenantID, token string) (any, *toolErr) {
	if h.opt.System == nil {
		return nil, &toolErr{Error: "system graphql is not configured on this engine."}
	}
	if text, handled, err := h.transportTool(ctx, op, vars, projectID, tenantID, token); handled {
		if err != nil {
			return nil, &toolErr{Error: err.Error(), Fix: engineHint(err.Error())}
		}
		var v any
		if json.Unmarshal([]byte(text), &v) == nil {
			return v, nil
		}
		return text, nil
	}
	query, ok := operations[op]
	if !ok {
		return nil, &toolErr{Error: "operation " + op + " is not available on this engine."}
	}
	raw, err := h.opt.System.GraphQL(ctx, token, projectID, tenantID, query, vars)
	if err != nil {
		msg := err.Error()
		if len(raw) > 0 {
			if _, e := shapeResult(raw); e != nil {
				return nil, e
			}
		}
		return nil, &toolErr{Error: msg, Fix: engineHint(msg)}
	}
	payload, e := shapeResult(raw)
	if e != nil {
		return nil, e
	}
	if payload == nil && (op == "get_data" || op == "probe_public_document") {
		return nil, &toolErr{Error: fmt.Sprintf("document not found: %v/%v", firstNonNil(vars["model"], vars["model_name"]), firstNonNil(vars["_id"], vars["id"])),
			Fix: "List documents with query_data(action: \"list\", model) to get a valid id."}
	}
	return payload, nil
}

// withNext adds a short next-step hint to write results.
func (h *Handler) withNext(ctx context.Context, t ToolSpec, act ActionSpec, payload any, args map[string]any, projectID, tenantID string, access AccessRecord) any {
	switch t.Name {
	case "manage_model", "manage_field", "manage_relation":
		if act.Name == "preview_transition" {
			return map[string]any{"result": payload, "next": "If not blocked, call manage_relation(action: \"migrate\") with the same arguments plus plan_hash (and acknowledgement when returned)."}
		}
		out := map[string]any{"staged": true, "result": payload}
		if status, e := h.runOp(ctx, "get_schema_versioning_status", map[string]any{}, projectID, tenantID, access.InternalToken); e == nil {
			if m, ok := status.(map[string]any); ok {
				out["pending_operations"] = m["pending_operations"]
			}
		}
		out["next"] = "Staged in the draft (not live yet). The user reviews and publishes it in the Console: " + h.consoleSchemaURL()
		return out
	case "query_data":
		if act.Name == "list" {
			if m, ok := payload.(map[string]any); ok {
				page, _ := args["page"].(int)
				if page == 0 {
					page = 1
				}
				limit, _ := args["limit"].(int)
				if limit == 0 {
					limit = listDataDefaultLimit
				}
				if count, ok := m["count"].(float64); ok {
					m["page"] = page
					m["has_more"] = float64(page*limit) < count
				}
				return m
			}
		}
	}
	return payload
}

func (h *Handler) consoleBase() string {
	if h.opt.Config != nil {
		if o := strings.TrimRight(strings.TrimSpace(h.opt.Config.CORSOrigin), "/"); o != "" && o != "*" && !strings.Contains(o, ",") {
			return o
		}
		if pub := strings.TrimSpace(h.opt.Config.MCPPublicURL); pub != "" {
			return strings.TrimSuffix(strings.TrimRight(pub, "/"), "/mcp")
		}
	}
	return ""
}

func (h *Handler) consoleSchemaURL() string {
	if base := h.consoleBase(); base != "" {
		return base + "/console/settings/schema-changes"
	}
	return "Console → Settings → Schema changes"
}

// runLocal handles actions that live in the adapter.
func (h *Handler) runLocal(ctx context.Context, name string, args map[string]any, access AccessRecord, scopeID, projectID, tenantID string) (any, *toolErr) {
	switch name {
	case "use_project":
		pid := strings.TrimSpace(str(args["project_id"]))
		tid := strings.TrimSpace(str(args["tenant_id"]))
		projects, e := h.runOp(ctx, "list_projects", map[string]any{}, "", "", access.InternalToken)
		if e != nil {
			return nil, e
		}
		var match map[string]any
		ids := []string{}
		if list, ok := projects.([]any); ok {
			for _, item := range list {
				if m, ok := item.(map[string]any); ok {
					ids = append(ids, fmt.Sprintf("%v (%v)", m["id"], m["name"]))
					if str(m["id"]) == pid || strings.EqualFold(str(m["name"]), pid) {
						match = m
					}
				}
			}
		}
		if match == nil {
			return nil, &toolErr{Error: fmt.Sprintf("project %q is not available to this connection.", pid), ValidValues: ids, Fix: "Use an id from list_projects."}
		}
		pid = str(match["id"])
		if err := h.store.SaveScope(scopeID, ScopeRecord{ProjectID: pid, TenantID: tid, ExpiresAt: h.now().Add(scopeTTL)}); err != nil {
			return nil, &toolErr{Error: "could not save the project selection: " + err.Error()}
		}
		out := map[string]any{"project": match, "tenant_id": tid}
		if models, e := h.runOp(ctx, "list_models", map[string]any{}, pid, tid, access.InternalToken); e == nil {
			names := []string{}
			if list, ok := models.([]any); ok {
				for _, m := range list {
					if mm, ok := m.(map[string]any); ok {
						names = append(names, str(mm["name"]))
					}
				}
			}
			out["models"] = names
		}
		out["next"] = "Project selected for this session. Read with query_* tools; change with manage_* tools."
		return out, nil
	case "get_context":
		out := map[string]any{
			"project_id":  projectID,
			"tenant_id":   tenantID,
			"can_write":   access.AllowWrite,
			"edition":     h.opt.Edition,
			"console_url": h.consoleBase(),
		}
		if projectID == "" {
			out["next"] = "No project selected: call list_projects, then use_project(project_id)."
			return out, nil
		}
		if p, e := h.runOp(ctx, "get_project_context", map[string]any{}, projectID, tenantID, access.InternalToken); e == nil {
			out["project"] = p
		}
		if s, e := h.runOp(ctx, "get_schema_versioning_status", map[string]any{}, projectID, tenantID, access.InternalToken); e == nil {
			out["schema_draft"] = s
		}
		if !access.AllowWrite {
			out["note"] = "Read-only connection: manage_* tools are hidden."
		}
		return out, nil
	case "related_data":
		if projectID == "" {
			return nil, &toolErr{Error: "No project selected.", Fix: "Call list_projects, then use_project(project_id). Then repeat this call."}
		}
		return h.relatedData(ctx, args, projectID, tenantID, access.InternalToken)
	case "get_guide":
		topic := str(args["topic"])
		if text, ok := guideText(topic); ok {
			return map[string]any{"topic": topic, "guide": text}, nil
		}
		return nil, &toolErr{Error: fmt.Sprintf("no guide %q.", topic), ValidValues: guideTopics()}
	}
	return nil, &toolErr{Error: "unknown local action " + name}
}

// relatedData lists the documents linked to one document. The engine's
// connection filter lists `model` anchored at a document of `to_model` when
// connection_type is forward, for has_one and has_many alike; relation_type is
// the relation as seen from the anchor model.
func (h *Handler) relatedData(ctx context.Context, args map[string]any, projectID, tenantID, token string) (any, *toolErr) {
	from := strings.TrimSpace(str(args["model"]))
	id := strings.TrimSpace(str(args["id"]))
	related := strings.TrimSpace(str(args["related"]))
	knownAs := strings.TrimSpace(str(args["known_as"]))
	notFound := &toolErr{Error: fmt.Sprintf("model %q not found.", from), Fix: "Use a name from query_schema(action: \"list_models\")."}
	info, e := h.runOp(ctx, "get_model_schema", map[string]any{"model_name": from}, projectID, tenantID, token)
	if e != nil {
		return nil, e
	}
	list, _ := info.([]any)
	if len(list) == 0 {
		return nil, notFound
	}
	model, _ := list[0].(map[string]any)
	if model == nil || !strings.EqualFold(str(model["name"]), from) {
		return nil, notFound
	}
	conns, _ := model["connections"].([]any)
	var match map[string]any
	options := []string{}
	for _, c := range conns {
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		name, ka := str(m["model"]), str(m["known_as"])
		label := name
		if ka != "" {
			label += " (known_as " + ka + ")"
		}
		options = append(options, label)
		if !strings.EqualFold(name, related) || (knownAs != "" && !strings.EqualFold(ka, knownAs)) {
			continue
		}
		if match != nil {
			return nil, &toolErr{Error: fmt.Sprintf("%s has more than one relation to %s.", from, related), ValidValues: options, Fix: "Repeat with known_as set to one of the relation names."}
		}
		match = m
	}
	if match == nil {
		e := &toolErr{Error: fmt.Sprintf("%s has no relation to %q.", from, related), ValidValues: options, Fix: "Use one of the related models in valid_values."}
		if len(options) == 0 {
			e.Fix = from + " has no relations; read its fields with query_schema(action: \"get_model\")."
		}
		return nil, e
	}
	related = str(match["model"])
	conn := map[string]any{
		"_id":             id,
		"model":           related,
		"to_model":        str(model["name"]),
		"relation_type":   str(match["relation"]),
		"connection_type": "forward",
	}
	if ka := str(match["known_as"]); ka != "" {
		conn["known_as"] = ka
	}
	vars := map[string]any{"model": related, "connection": conn, "limit": clampListLimit(args["limit"])}
	if w, ok := args["where"]; ok {
		vars["where"] = w
	}
	if p, ok := args["page"]; ok {
		vars["page"] = p
	}
	payload, e := h.runOp(ctx, "list_related_data", vars, projectID, tenantID, token)
	if e != nil {
		return nil, e
	}
	if m, ok := payload.(map[string]any); ok {
		m["relation"] = fmt.Sprintf("%s %s %s", str(model["name"]), str(match["relation"]), related)
		return m, nil
	}
	return payload, nil
}

func toolJSON(id any, payload any) jsonRPC {
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte(fmt.Sprint(payload))
	}
	return result(id, map[string]any{
		"content": []map[string]string{{"type": "text", "text": string(raw)}},
	})
}

func toolJSONError(id any, e *toolErr) jsonRPC {
	raw, _ := json.Marshal(e)
	return result(id, map[string]any{
		"content": []map[string]string{{"type": "text", "text": string(raw)}},
		"isError": true,
	})
}

func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func firstNonNil(vals ...any) any {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}

var _ = http.StatusOK
