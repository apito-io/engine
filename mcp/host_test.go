package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestHostToolsLeaveOutDestructiveActions(t *testing.T) {
	h, _, _ := mountForExecute(t, "pro")
	tools := h.HostTools([]string{"query_schema", "manage_data", "use_project", "no_such_tool"})
	if len(tools) != 2 || tools[0].Name != "query_schema" || tools[1].Name != "manage_data" {
		t.Fatalf("tools = %+v", tools)
	}
	if tools[0].Write || !tools[1].Write {
		t.Fatalf("write flags: query_schema=%v manage_data=%v", tools[0].Write, tools[1].Write)
	}
	raw, _ := json.Marshal(tools[1].Schema)
	if strings.Contains(string(raw), `"delete"`) || !strings.Contains(string(raw), `"upsert"`) {
		t.Fatalf("manage_data schema must offer upsert and not delete: %s", raw)
	}
}

func TestInspectSurfaceCall(t *testing.T) {
	h, _, _ := mountForExecute(t, "pro")
	if c := h.InspectSurfaceCall("manage_data", map[string]any{"action": "upsert", "model": "book", "data": map[string]any{"title": "Dune"}}); !c.Write || c.Refused != "" || c.Action != "upsert" {
		t.Fatalf("upsert = %+v", c)
	}
	if c := h.InspectSurfaceCall("manage_data", map[string]any{"action": "delete", "model": "book", "id": "1"}); c.Refused == "" {
		t.Fatalf("delete must be refused: %+v", c)
	}
	if c := h.InspectSurfaceCall("query_schema", map[string]any{"action": "list_models"}); c.Write || c.Refused != "" {
		t.Fatalf("read = %+v", c)
	}
	if c := h.InspectSurfaceCall("use_project", map[string]any{"project_id": "p1"}); c.Refused == "" {
		t.Fatalf("use_project must be refused: %+v", c)
	}
}

func TestExecuteSurfaceRunsAsTheCaller(t *testing.T) {
	h, system, audited := mountForExecute(t, "pro")
	res, err := h.ExecuteSurface(context.Background(), SurfaceRequest{
		Token: "apt_internal", ProjectID: "p1", Tool: "query_schema", Args: map[string]any{"action": "list_models", "project_id": "other"}, Transport: "console-assistant",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(system.query, "projectModelsInfo") || res.Text != "true" {
		t.Fatalf("query=%q text=%q", system.query, res.Text)
	}
	last := (*audited)[len(*audited)-1]
	if last.Tool != "query_schema" || last.Action != "list_models" || last.Transport != "console-assistant" || last.ProjectID != "p1" || !last.ScopeOK {
		t.Fatalf("audit = %+v", last)
	}
}

func TestExecuteSurfaceRefusals(t *testing.T) {
	h, system, _ := mountForExecute(t, "pro")
	ctx := context.Background()
	write := SurfaceRequest{Token: "apt_internal", ProjectID: "p1", Tool: "manage_data", Args: map[string]any{"action": "upsert", "model": "book", "data": map[string]any{"title": "Dune"}}}
	if _, err := h.ExecuteSurface(ctx, write); !errors.Is(err, ErrToolNotAllowed) || system.query != "" {
		t.Fatalf("unapproved write: err=%v query=%q", err, system.query)
	}
	del := SurfaceRequest{Token: "apt_internal", ProjectID: "p1", Tool: "manage_data", AllowWrite: true, Args: map[string]any{"action": "delete", "model": "book", "id": "1", "confirm": true}}
	if _, err := h.ExecuteSurface(ctx, del); !errors.Is(err, ErrToolNotAllowed) || system.query != "" {
		t.Fatalf("delete must never run: err=%v query=%q", err, system.query)
	}
	if _, err := h.ExecuteSurface(ctx, SurfaceRequest{ProjectID: "p1", Tool: "query_schema", Args: map[string]any{"action": "list_models"}}); !errors.Is(err, ErrToolNotAllowed) {
		t.Fatalf("no token: %v", err)
	}
	if _, err := h.ExecuteSurface(ctx, SurfaceRequest{Token: "t", Tool: "nope"}); !errors.Is(err, ErrUnknownTool) {
		t.Fatalf("unknown: %v", err)
	}
	write.AllowWrite = true
	if _, err := h.ExecuteSurface(ctx, write); err != nil || !strings.Contains(system.query, "upsert") {
		t.Fatalf("approved write: err=%v query=%q", err, system.query)
	}
}

func TestExecuteSurfaceReturnsFixableErrors(t *testing.T) {
	h, _, _ := mountForExecute(t, "pro")
	res, err := h.ExecuteSurface(context.Background(), SurfaceRequest{Token: "apt_internal", ProjectID: "p1", Tool: "query_schema", Args: map[string]any{"action": "no_such_action"}})
	if err != nil || !strings.Contains(res.Text, "error") {
		t.Fatalf("res=%q err=%v", res.Text, err)
	}
}
