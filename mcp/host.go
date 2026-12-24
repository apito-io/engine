package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// HostTool is a remote (v2) tool as a trusted in-process host offers it to
// its own model: destructive actions are left out of the schema, because a
// host never runs them (they stay in the Console).
type HostTool struct {
	Name        string
	Description string
	// Write is true when any offered action changes data.
	Write  bool
	Schema map[string]any
}

// HostTools returns the named surface tools for this engine's edition, in the
// order given, without destructive actions. Unknown names are skipped.
func (h *Handler) HostTools(names []string) []HostTool {
	out := []HostTool{}
	for _, name := range names {
		t, ok := findSurfaceTool(name)
		if !ok || (h.opt.Edition == "open" && t.ProOnly) {
			continue
		}
		safe := t
		safe.Actions = nil
		write := false
		for _, a := range t.visibleActions(h.opt.Edition) {
			if a.destructive() || (a.Local != "" && !hostLocalAction(a.Local)) {
				continue
			}
			safe.Actions = append(safe.Actions, a)
			write = write || actionWrites(t, a)
		}
		if len(safe.Actions) == 0 {
			continue
		}
		out = append(out, HostTool{Name: t.Name, Description: t.Description, Write: write, Schema: safe.inputSchema(h.opt.Edition)})
	}
	return out
}

// hostLocalAction lists the adapter-local actions a host may run. Scope
// actions (use_project, get_context) belong to remote sessions: a host
// already knows the caller's project.
func hostLocalAction(name string) bool {
	return name == "get_guide" || name == "related_data"
}

func actionWrites(t ToolSpec, a ActionSpec) bool {
	if t.Kind != KindWrite {
		return false
	}
	if a.Op != "" && classify(a.Op) == accessRead {
		return false
	}
	return a.Local == ""
}

// HostCall says what a surface call would do, without running it: the
// resolved action, and whether it writes or is refused. Hosts use it to ask
// the person before a write.
type HostCall struct {
	Tool, Action string
	Write        bool
	// Refused explains why the host must not run this call; empty when allowed.
	Refused string
}

// InspectSurfaceCall resolves the action of a surface call.
func (h *Handler) InspectSurfaceCall(name string, args map[string]any) HostCall {
	t, ok := findSurfaceTool(name)
	if !ok || (h.opt.Edition == "open" && t.ProOnly) {
		return HostCall{Tool: name, Refused: fmt.Sprintf("there is no tool called %s", name)}
	}
	act, _, verr := resolveCall(t, h.opt.Edition, copyArgs(args))
	call := HostCall{Tool: t.Name, Action: act.Name, Write: actionWrites(t, act)}
	switch {
	case verr != nil:
		// Let it run as a read so the model sees the validation message;
		// a write still needs approval.
		call.Write = t.Kind == KindWrite
	case act.destructive():
		call.Refused = fmt.Sprintf("%s(action: %q) removes or overwrites data; that is done in the Console", t.Name, act.Name)
	case act.Local != "" && !hostLocalAction(act.Local):
		call.Refused = fmt.Sprintf("%s is for remote MCP sessions", t.Name)
	}
	return call
}

// SurfaceRequest is one surface (v2) tool call from a trusted in-process host.
// Token is the caller's own credential, so the engine applies that caller's
// permissions; the project comes from the host, never from the model.
type SurfaceRequest struct {
	Token     string
	ProjectID string
	TenantID  string
	Tool      string
	Args      map[string]any
	// AllowWrite is set by the host once the person approved this exact call.
	AllowWrite bool
	Transport  string
}

// ExecuteSurface runs a surface tool in-process with the same validation,
// operation mapping, result shaping and audit as tools/call on /mcp. Bad
// arguments come back as a result (error, fix, example) the model can act
// on; refusals come back as ErrToolNotAllowed / ErrUnknownTool.
func (h *Handler) ExecuteSurface(ctx context.Context, req SurfaceRequest) (ExecuteResult, error) {
	t, ok := findSurfaceTool(req.Tool)
	if !ok || (h.opt.Edition == "open" && t.ProOnly) {
		return ExecuteResult{}, fmt.Errorf("%w: %s", ErrUnknownTool, req.Tool)
	}
	if strings.TrimSpace(req.Token) == "" {
		return ExecuteResult{}, fmt.Errorf("%w: a caller token is required", ErrToolNotAllowed)
	}
	args := copyArgs(req.Args)
	delete(args, "project_id")
	delete(args, "tenant_id")
	delete(args, "confirm")
	transport := req.Transport
	if transport == "" {
		transport = "in-process"
	}
	act, args, verr := resolveCall(t, h.opt.Edition, args)
	audit := AuditEvent{Tool: t.Name, Action: act.Name, Transport: transport, Edition: h.opt.Edition, ProjectID: req.ProjectID, TenantID: req.TenantID}
	finish := func(payload any, e *toolErr) (ExecuteResult, error) {
		if e != nil {
			audit.Error = e.Error
			h.audit(ctx, audit)
			raw, _ := json.Marshal(e)
			return ExecuteResult{Text: string(raw)}, nil
		}
		audit.ScopeOK = true
		h.audit(ctx, audit)
		raw, err := json.Marshal(payload)
		if err != nil {
			return ExecuteResult{}, err
		}
		return ExecuteResult{Text: string(raw)}, nil
	}
	if verr != nil {
		return finish(nil, verr)
	}
	refuse := func(msg string) (ExecuteResult, error) {
		audit.Error = msg
		h.audit(ctx, audit)
		return ExecuteResult{}, fmt.Errorf("%w: %s", ErrToolNotAllowed, msg)
	}
	if act.destructive() {
		return refuse(fmt.Sprintf("%s(action: %q) removes or overwrites data; do it in the Console", t.Name, act.Name))
	}
	if act.Local != "" && !hostLocalAction(act.Local) {
		return refuse(t.Name + " is for remote MCP sessions")
	}
	if actionWrites(t, act) && !req.AllowWrite {
		return refuse(fmt.Sprintf("%s(action: %q) needs approval first", t.Name, act.Name))
	}
	access := AccessRecord{InternalToken: req.Token, AllowWrite: req.AllowWrite}
	if act.Local != "" {
		return finish(h.runLocal(ctx, act.Local, args, access, "", req.ProjectID, req.TenantID))
	}
	if req.ProjectID == "" && t.Name != "list_projects" {
		return finish(nil, &toolErr{Error: "No project is open.", Fix: "Open a project in the Console first."})
	}
	vars := gqlVariables(act, args, req.ProjectID, req.TenantID)
	payload, e := h.runOp(ctx, act.Op, vars, req.ProjectID, req.TenantID, req.Token)
	if e != nil {
		return finish(nil, e)
	}
	return finish(h.withNext(ctx, t, act, payload, args, req.ProjectID, req.TenantID, access), nil)
}

func copyArgs(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
