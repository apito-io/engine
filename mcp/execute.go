package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
)

// Access classes a host can use to decide how to present a tool.
const (
	AccessRead        = accessRead
	AccessWrite       = accessWrite
	AccessDestructive = accessDestructive
	AccessGuide       = accessGuide
	AccessScope       = accessScope
)

// ErrToolNotAllowed means the tool exists but this call may not run it.
var ErrToolNotAllowed = errors.New("tool not allowed")

// ErrUnknownTool means no tool has that name in this edition.
var ErrUnknownTool = errors.New("unknown tool")

var mounted atomic.Pointer[Handler]

// Mounted returns the handler registered by the last Mount, or nil.
func Mounted() *Handler { return mounted.Load() }

// InputSchema is the JSON schema of the tool's arguments, as tools/list sends it.
func (t Tool) InputSchema() map[string]any { return t.schema() }

// FindTool looks a tool up by name in the full catalog.
func FindTool(name string) (Tool, bool) { return findTool(name) }

// ExecuteRequest is one tool call from a trusted in-process host. Token is the
// caller's own credential, so the engine applies that caller's permissions.
type ExecuteRequest struct {
	Token     string
	ProjectID string
	TenantID  string
	Name      string
	Args      map[string]any
	// AllowWrite must be set by the host once the person has approved this
	// exact call. Destructive tools never run through ExecuteTool.
	AllowWrite bool
	// Transport labels the audit event, e.g. "console".
	Transport string
}

// ExecuteResult is the tool output. NotFound is set when the call worked but
// the record does not exist.
type ExecuteResult struct {
	Text     string
	NotFound string
}

// ExecuteTool runs a catalog tool in-process with the same mapping and audit
// as the /mcp endpoint. The project comes from the request, not from a scope
// lease: the host has already resolved it from the caller's session.
func (h *Handler) ExecuteTool(ctx context.Context, req ExecuteRequest) (ExecuteResult, error) {
	tool, ok := findTool(req.Name)
	if !ok || (h.opt.Edition == "open" && tool.ProOnly) {
		return ExecuteResult{}, fmt.Errorf("%w: %s", ErrUnknownTool, req.Name)
	}
	if strings.TrimSpace(req.Token) == "" {
		return ExecuteResult{}, fmt.Errorf("%w: a caller token is required", ErrToolNotAllowed)
	}
	switch tool.Access {
	case accessScope:
		return ExecuteResult{}, fmt.Errorf("%w: %s is for remote MCP clients", ErrToolNotAllowed, req.Name)
	case accessDestructive:
		return ExecuteResult{}, fmt.Errorf("%w: %s changes or removes data permanently; do it in the Console", ErrToolNotAllowed, req.Name)
	case accessWrite:
		if !req.AllowWrite {
			return ExecuteResult{}, fmt.Errorf("%w: %s needs approval first", ErrToolNotAllowed, req.Name)
		}
	}
	args := aliasArgs(req.Name, req.Args)
	if req.ProjectID != "" {
		args["project_id"] = req.ProjectID
	}
	if req.TenantID != "" {
		args["tenant_id"] = req.TenantID
	}
	transport := req.Transport
	if transport == "" {
		transport = "in-process"
	}
	audit := AuditEvent{Tool: req.Name, Transport: transport, Edition: h.opt.Edition, ProjectID: req.ProjectID, TenantID: req.TenantID, ScopeOK: true}
	if text, handled, err := h.localTool(req.Name, args); handled {
		audit.Error = errString(err)
		h.audit(ctx, audit)
		return ExecuteResult{Text: text}, err
	}
	text, notFound, err := h.execute(ctx, req.Name, args, req.ProjectID, req.TenantID, req.Token)
	audit.Error = errString(err)
	h.audit(ctx, audit)
	return ExecuteResult{Text: text, NotFound: notFound}, err
}
