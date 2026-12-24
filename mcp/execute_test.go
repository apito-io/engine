package mcp

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apito-io/engine/models"
	"github.com/labstack/echo/v4"
)

func mountForExecute(t *testing.T, edition string) (*Handler, *recordingSystem, *[]AuditEvent) {
	t.Helper()
	system := &recordingSystem{}
	audited := []AuditEvent{}
	h, err := Mount(echo.New(), Options{
		Config:    &models.Config{MCPPublicURL: "http://example.com"},
		StorePath: filepath.Join(t.TempDir(), "oauth.json"),
		System:    system,
		Edition:   edition,
		Audit:     auditFunc(func(event AuditEvent) { audited = append(audited, event) }),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, system, &audited
}

func TestExecuteToolRunsReadsAsTheCallerAndAudits(t *testing.T) {
	h, system, audited := mountForExecute(t, "pro")
	if Mounted() != h {
		t.Fatal("Mount must register the handler")
	}
	res, err := h.ExecuteTool(context.Background(), ExecuteRequest{
		Token: "apt_internal", ProjectID: "p1", Name: "list_models", Transport: "console",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, `"ok":true`) {
		t.Fatalf("token or project did not reach the system call: %s", res.Text)
	}
	if system.query == "" {
		t.Fatal("no system query ran")
	}
	if len(*audited) != 1 || (*audited)[0].Transport != "console" || (*audited)[0].Tool != "list_models" || (*audited)[0].ProjectID != "p1" {
		t.Fatalf("audit = %+v", *audited)
	}
}

func TestExecuteToolNeedsApprovalForWrites(t *testing.T) {
	h, system, audited := mountForExecute(t, "pro")
	req := ExecuteRequest{Token: "apt_internal", ProjectID: "p1", Name: "upsert_data", Args: map[string]any{"model": "product", "payload": map[string]any{"name": "Mug"}}}
	if _, err := h.ExecuteTool(context.Background(), req); !errors.Is(err, ErrToolNotAllowed) {
		t.Fatalf("unapproved write: %v", err)
	}
	if system.query != "" || len(*audited) != 0 {
		t.Fatal("an unapproved write must not reach the engine")
	}
	req.AllowWrite = true
	if _, err := h.ExecuteTool(context.Background(), req); err != nil {
		t.Fatalf("approved write: %v", err)
	}
	if system.query == "" {
		t.Fatal("approved write did not run")
	}
}

func TestExecuteToolNeverRunsDestructiveOrScopeTools(t *testing.T) {
	h, system, _ := mountForExecute(t, "pro")
	for _, name := range []string{"delete_model", "delete_data", "discard_schema_draft", "prepare_project_scope"} {
		_, err := h.ExecuteTool(context.Background(), ExecuteRequest{Token: "apt_internal", ProjectID: "p1", Name: name, AllowWrite: true,
			Args: map[string]any{"confirm_destructive": true, "acknowledge_permanent_deletion": true}})
		if !errors.Is(err, ErrToolNotAllowed) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if system.query != "" {
		t.Fatal("a refused tool reached the engine")
	}
}

func TestExecuteToolHidesProToolsInOpenEditionAndNeedsToken(t *testing.T) {
	h, _, _ := mountForExecute(t, "open")
	if _, err := h.ExecuteTool(context.Background(), ExecuteRequest{Token: "t", Name: "list_tenants"}); !errors.Is(err, ErrUnknownTool) {
		t.Fatalf("pro tool in open edition: %v", err)
	}
	if _, err := h.ExecuteTool(context.Background(), ExecuteRequest{Name: "list_models"}); !errors.Is(err, ErrToolNotAllowed) {
		t.Fatalf("no token: %v", err)
	}
}

func TestExecuteToolRefusesPublish(t *testing.T) {
	h, _, _ := mountForExecute(t, "pro")
	_, err := h.ExecuteTool(context.Background(), ExecuteRequest{Token: "t", ProjectID: "p1", Name: "publish_schema", AllowWrite: true})
	if err == nil || !strings.Contains(err.Error(), "publish") {
		t.Fatalf("publish_schema: %v", err)
	}
}
