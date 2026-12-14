package resolver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/services"
	"github.com/apito-io/engine/services/schemadraft"
	"github.com/apito-io/open_driver/cache/memory"
	"github.com/labstack/echo/v4"
)

type schemaDraftAuthDriver struct {
	trackingSystemDriver
	project *models.Project
}

func (d *schemaDraftAuthDriver) GetProject(_ context.Context, projectID string) (*models.Project, error) {
	if d.project == nil || d.project.ID != projectID {
		return nil, nil
	}
	copied := *d.project
	return &copied, nil
}

func useSchemaDraftDir(t *testing.T) {
	t.Helper()
	schemadraft.RootDir = t.TempDir()
	t.Cleanup(func() { schemadraft.RootDir = "" })
}

func seedSchemaDraft(t *testing.T, projectID string) {
	t.Helper()
	if _, err := schemadraft.Append(projectID, schemadraft.Op{
		ID:   "op-1",
		Type: "create_model",
		Args: map[string]interface{}{"name": "note"},
	}); err != nil {
		t.Fatal(err)
	}
}

func schemaDraftOpCount(t *testing.T, projectID string) int {
	t.Helper()
	file, err := schemadraft.Load(projectID)
	if err != nil {
		t.Fatal(err)
	}
	return len(file.Ops)
}

func newSchemaDraftAuthServer(t *testing.T) *GraphQLServer {
	t.Helper()
	t.Setenv("APITO_ACCESS_POLICY_MODE", services.AccessPolicyEnforce)
	cache, err := memory.GetMemoryCacheDriver(&models.Config{})
	if err != nil {
		t.Fatal(err)
	}
	return &GraphQLServer{
		Cfg:          &models.Config{},
		SystemDriver: &schemaDraftAuthDriver{project: &models.Project{ID: "proj_a"}},
		ProjectCache: cache,
	}
}

func callLocalSchemaDraft(t *testing.T, gs *GraphQLServer, method, rawQuery string, setup func(echo.Context)) (int, string) {
	t.Helper()
	target := "/system/project/schema-draft"
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	if setup != nil {
		setup(c)
	}
	if err := HandleLocalSchemaDraft(c, gs); err != nil {
		t.Fatalf("handler: %v", err)
	}
	return rec.Code, rec.Body.String()
}

func withProjectSession(role string, projectUser, readOnly bool) func(echo.Context) {
	return func(c echo.Context) {
		c.Set("user", "user_1")
		c.Set("project", "proj_a")
		c.Set("role", role)
		if projectUser {
			c.Set("is_project_user", true)
		}
		if readOnly {
			c.Set("read_only", true)
		}
	}
}

func withReadOnlyAccessToken(c echo.Context) {
	c.Set("user", "user_1")
	c.Set("project", "proj_a")
	c.Set("role", "admin")
	c.Set("access_principal", &models.AccessPrincipal{
		TokenID:      "tok",
		IssuerUserID: "user_1",
		Capabilities: []string{CapSchemaRead},
		TokenType:    "access_token",
		Preset:       "read_only",
	})
}

func TestLocalSchemaDraftRejectsNonAdmin(t *testing.T) {
	useSchemaDraftDir(t)
	gs := newSchemaDraftAuthServer(t)
	for _, role := range []string{"read_only", "viewer"} {
		for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPost} {
			for _, seeded := range []bool{false, true} {
				if seeded {
					seedSchemaDraft(t, "proj_a")
				}
				code, body := callLocalSchemaDraft(t, gs, method, "", withProjectSession(role, false, false))
				if code != http.StatusForbidden {
					t.Fatalf("%s role=%s seeded=%v: got %d %s", method, role, seeded, code, body)
				}
				if strings.Contains(body, "no schema draft") {
					t.Fatalf("%s role=%s leaked draft state: %s", method, role, body)
				}
				if seeded && schemaDraftOpCount(t, "proj_a") != 1 {
					t.Fatalf("%s role=%s changed the draft", method, role)
				}
				_ = schemadraft.Remove("proj_a")
			}
		}
	}
}

func TestLocalSchemaDraftRejectsProjectUserAdminRole(t *testing.T) {
	useSchemaDraftDir(t)
	gs := newSchemaDraftAuthServer(t)
	seedSchemaDraft(t, "proj_a")
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPost} {
		code, body := callLocalSchemaDraft(t, gs, method, "", withProjectSession("admin", true, false))
		if code != http.StatusForbidden {
			t.Fatalf("%s: got %d %s", method, code, body)
		}
		if schemaDraftOpCount(t, "proj_a") != 1 {
			t.Fatalf("%s discarded the draft", method)
		}
	}
}

func TestLocalSchemaDraftRejectsProjectAPIKeyAndAppUserXApitoKey(t *testing.T) {
	useSchemaDraftDir(t)
	gs := newSchemaDraftAuthServer(t)
	seedSchemaDraft(t, "proj_a")
	cases := map[string]func(echo.Context){
		"admin_project_api_key": func(c echo.Context) {
			withProjectSession("admin", false, false)(c)
			c.Set("auth_plane", "project_api_key")
		},
		"reader_app_user_x_apito_key": func(c echo.Context) {
			withProjectSession("reader", true, false)(c)
			c.Set("auth_plane", "project_api_key")
		},
	}
	for name, setup := range cases {
		for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPost} {
			code, body := callLocalSchemaDraft(t, gs, method, "project_id=proj_a", setup)
			if code != http.StatusForbidden {
				t.Fatalf("%s %s: got %d %s", name, method, code, body)
			}
			if schemaDraftOpCount(t, "proj_a") != 1 {
				t.Fatalf("%s %s touched the draft", name, method)
			}
		}
	}
}

func TestLocalSchemaDraftRejectsOtherProject(t *testing.T) {
	useSchemaDraftDir(t)
	gs := newSchemaDraftAuthServer(t)
	seedSchemaDraft(t, "proj_b")
	for _, setup := range []struct {
		name    string
		session func(echo.Context)
		message string
	}{
		{name: "read-only", session: withProjectSession("read_only", false, false), message: "admin role required"},
		{name: "admin", session: withProjectSession("admin", false, false), message: "project_id does not match authenticated project"},
	} {
		for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPost} {
			code, body := callLocalSchemaDraft(t, gs, method, "project_id=proj_b", setup.session)
			if code != http.StatusForbidden || !strings.Contains(body, setup.message) {
				t.Fatalf("%s %s: got %d %s", setup.name, method, code, body)
			}
			if schemaDraftOpCount(t, "proj_b") != 1 {
				t.Fatalf("%s %s touched proj_b", setup.name, method)
			}
		}
	}
}

func TestLocalSchemaDraftRejectsMissingProject(t *testing.T) {
	useSchemaDraftDir(t)
	gs := newSchemaDraftAuthServer(t)
	seedSchemaDraft(t, "proj_b")
	setups := map[string]func(echo.Context){
		"session": func(c echo.Context) {
			c.Set("user", "user_1")
			c.Set("role", "admin")
		},
		// apt_ with every schema capability but no X-Apito-Project-Id.
		"access_token": func(c echo.Context) {
			c.Set("user", "user_1")
			c.Set("role", "admin")
			c.Set("access_principal", &models.AccessPrincipal{
				TokenID:      "tok",
				IssuerUserID: "user_1",
				Capabilities: []string{CapSchemaRead, CapSchemaWrite, CapSchemaPublish},
				TokenType:    "access_token",
			})
		},
	}
	for name, setup := range setups {
		for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPost} {
			code, body := callLocalSchemaDraft(t, gs, method, "project_id=proj_b", setup)
			if code != http.StatusForbidden || !strings.Contains(body, "project id is required") {
				t.Fatalf("%s %s: got %d %s", name, method, code, body)
			}
			if schemaDraftOpCount(t, "proj_b") != 1 {
				t.Fatalf("%s %s touched proj_b", name, method)
			}
		}
	}
}

func TestLocalSchemaDraftReadOnlyAccessToken(t *testing.T) {
	useSchemaDraftDir(t)
	gs := newSchemaDraftAuthServer(t)
	seedSchemaDraft(t, "proj_a")

	code, body := callLocalSchemaDraft(t, gs, http.MethodGet, "project_id=proj_a", withReadOnlyAccessToken)
	if code != http.StatusOK || !strings.Contains(body, "op-1") {
		t.Fatalf("GET: got %d %s", code, body)
	}
	for _, method := range []string{http.MethodDelete, http.MethodPost} {
		code, body = callLocalSchemaDraft(t, gs, method, "", withReadOnlyAccessToken)
		if code != http.StatusForbidden || !strings.Contains(body, "CAPABILITY_DENIED") {
			t.Fatalf("%s: got %d %s", method, code, body)
		}
		if schemaDraftOpCount(t, "proj_a") != 1 {
			t.Fatalf("%s discarded the draft", method)
		}
	}
}

func TestLocalSchemaDraftReadOnlyProjectBlocksWrites(t *testing.T) {
	useSchemaDraftDir(t)
	gs := newSchemaDraftAuthServer(t)
	seedSchemaDraft(t, "proj_a")
	session := withProjectSession("admin", false, true)

	code, body := callLocalSchemaDraft(t, gs, http.MethodGet, "", session)
	if code != http.StatusOK || !strings.Contains(body, "op-1") {
		t.Fatalf("GET: got %d %s", code, body)
	}
	for _, method := range []string{http.MethodDelete, http.MethodPost} {
		code, body = callLocalSchemaDraft(t, gs, method, "", session)
		if code != http.StatusForbidden || !strings.Contains(body, "project is read-only") {
			t.Fatalf("%s: got %d %s", method, code, body)
		}
		if schemaDraftOpCount(t, "proj_a") != 1 {
			t.Fatalf("%s discarded the draft", method)
		}
	}
}

func TestLocalSchemaDraftAdminOwnProject(t *testing.T) {
	useSchemaDraftDir(t)
	gs := newSchemaDraftAuthServer(t)
	seedSchemaDraft(t, "proj_a")
	session := withProjectSession("admin", false, false)

	for _, query := range []string{"", "project_id=proj_a"} {
		code, body := callLocalSchemaDraft(t, gs, http.MethodGet, query, session)
		if code != http.StatusOK || !strings.Contains(body, "op-1") {
			t.Fatalf("GET %q: got %d %s", query, code, body)
		}
	}
	code, body := callLocalSchemaDraft(t, gs, http.MethodDelete, "project_id=proj_a", session)
	if code != http.StatusOK {
		t.Fatalf("DELETE: got %d %s", code, body)
	}
	if schemaDraftOpCount(t, "proj_a") != 0 {
		t.Fatal("admin delete left the draft in place")
	}
	code, body = callLocalSchemaDraft(t, gs, http.MethodPost, "", session)
	if code != http.StatusBadRequest || !strings.Contains(body, "no schema draft to publish") {
		t.Fatalf("POST empty draft: got %d %s", code, body)
	}
}

// An admin POST with a non-empty draft passes the gate and reaches replay.
// The op type has no replay function, so replay fails without needing a
// schema database, and the draft stays on disk.
func TestLocalSchemaDraftAdminPublishReachesReplay(t *testing.T) {
	useSchemaDraftDir(t)
	gs := newSchemaDraftAuthServer(t)
	if _, err := schemadraft.Append("proj_a", schemadraft.Op{ID: "op-x", Type: "not_a_schema_op"}); err != nil {
		t.Fatal(err)
	}
	session := withProjectSession("admin", false, false)

	for _, query := range []string{"", "project_id=proj_a"} {
		code, body := callLocalSchemaDraft(t, gs, http.MethodPost, query, session)
		if code != http.StatusBadRequest || !strings.Contains(body, "cannot publish not_a_schema_op") {
			t.Fatalf("POST %q: got %d %s", query, code, body)
		}
		if schemaDraftOpCount(t, "proj_a") != 1 {
			t.Fatalf("POST %q removed a draft that failed to publish", query)
		}
	}
}
