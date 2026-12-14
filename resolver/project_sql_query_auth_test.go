package resolver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/apito-io/engine/authz"
	"github.com/apito-io/engine/interfaces"
	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/services"
	"github.com/apito-io/open_driver/cache/memory"
	"github.com/labstack/echo/v4"
)

type sqlQueryFakeDriver struct {
	interfaces.ProjectDBInterface
	called bool
}

func (d *sqlQueryFakeDriver) QueryReadOnly(_ context.Context, _ string, _ int) ([]string, [][]interface{}, error) {
	d.called = true
	return []string{"id"}, [][]interface{}{{"row-1"}}, nil
}

type sqlQueryFakeExecutor struct {
	interfaces.GraphQLExecutorInterface
	driver interfaces.ProjectDBInterface
}

func (e *sqlQueryFakeExecutor) GetProjectDriver(_ context.Context) (interfaces.ProjectDBInterface, error) {
	return e.driver, nil
}

func newSQLQueryAuthServer(t *testing.T) (*GraphQLServer, *sqlQueryFakeDriver) {
	t.Helper()
	t.Setenv("APITO_ACCESS_POLICY_MODE", services.AccessPolicyEnforce)
	cache, err := memory.GetMemoryCacheDriver(&models.Config{})
	if err != nil {
		t.Fatal(err)
	}
	drv := &sqlQueryFakeDriver{}
	gs := &GraphQLServer{
		Cfg:             &models.Config{},
		SystemDriver:    &schemaDraftAuthDriver{project: &models.Project{ID: "proj_a"}},
		ProjectCache:    cache,
		GraphQLExecutor: &sqlQueryFakeExecutor{driver: drv},
	}
	return gs, drv
}

func callProjectSQLQuery(t *testing.T, gs *GraphQLServer, sql string, setup func(echo.Context)) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/system/project/sql-query", strings.NewReader(`{"sql":"`+sql+`"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	if setup != nil {
		setup(c)
	}
	if err := HandleProjectSQLQuery(c, gs); err != nil {
		t.Fatalf("handler: %v", err)
	}
	return rec.Code, rec.Body.String()
}

func TestProjectSQLQueryRejectsNonAdminRoles(t *testing.T) {
	gs, drv := newSQLQueryAuthServer(t)
	for _, role := range []string{"read_only", "viewer", "developer", "demo"} {
		code, body := callProjectSQLQuery(t, gs, "SELECT * FROM secret", withProjectSession(role, false, false))
		if code != http.StatusForbidden {
			t.Fatalf("role=%s: got %d %s", role, code, body)
		}
		if drv.called {
			t.Fatalf("role=%s executed SQL", role)
		}
	}
}

func TestProjectSQLQueryRejectsProjectUserAdminRole(t *testing.T) {
	gs, drv := newSQLQueryAuthServer(t)
	code, body := callProjectSQLQuery(t, gs, "SELECT * FROM secret", withProjectSession("admin", true, false))
	if code != http.StatusForbidden {
		t.Fatalf("got %d %s", code, body)
	}
	if drv.called {
		t.Fatal("project user executed SQL")
	}
}

func TestProjectSQLQueryRejectsProjectAPIKeyAndAppUserXApitoKey(t *testing.T) {
	gs, drv := newSQLQueryAuthServer(t)
	cases := map[string]func(echo.Context){
		"admin_project_api_key": func(c echo.Context) {
			withProjectSession("admin", false, false)(c)
			c.Set("auth_plane", "project_api_key")
		},
		"reader_project_api_key": func(c echo.Context) {
			withProjectSession("reader", false, false)(c)
			c.Set("auth_plane", "project_api_key")
		},
		"reader_app_user_x_apito_key": func(c echo.Context) {
			withProjectSession("reader", true, false)(c)
			c.Set("auth_plane", "project_api_key")
		},
	}
	for name, setup := range cases {
		code, body := callProjectSQLQuery(t, gs, "SELECT * FROM secret", setup)
		if code != http.StatusForbidden {
			t.Fatalf("%s: got %d %s", name, code, body)
		}
		if drv.called {
			t.Fatalf("%s executed SQL", name)
		}
	}
}

func TestProjectSQLQueryAccessTokenCapabilityChecks(t *testing.T) {
	gs, drv := newSQLQueryAuthServer(t)
	code, body := callProjectSQLQuery(t, gs, "SELECT * FROM secret", withReadOnlyAccessToken)
	if code != http.StatusForbidden || !strings.Contains(body, "CAPABILITY_DENIED") {
		t.Fatalf("read_only apt_ without database.read: got %d %s", code, body)
	}
	if drv.called {
		t.Fatal("read_only apt_ executed SQL")
	}

	code, body = callProjectSQLQuery(t, gs, "SELECT * FROM posts", func(c echo.Context) {
		c.Set("user", "user_1")
		c.Set("project", "proj_a")
		c.Set("role", "admin")
		c.Set("auth_plane", "access_token")
		c.Set("access_principal", &models.AccessPrincipal{
			TokenID:      "tok",
			IssuerUserID: "user_1",
			Capabilities: []string{authz.CapDatabaseRead},
			TokenType:    "access_token",
		})
	})
	if code != http.StatusOK || !strings.Contains(body, "row-1") {
		t.Fatalf("apt_ with database.read + admin: got %d %s", code, body)
	}
	if !drv.called {
		t.Fatal("expected SQL execution for authorized apt_")
	}
}

func TestProjectSQLQueryAllowsConsoleAdminSession(t *testing.T) {
	gs, drv := newSQLQueryAuthServer(t)
	code, body := callProjectSQLQuery(t, gs, "SELECT * FROM posts", func(c echo.Context) {
		withProjectSession("admin", false, false)(c)
		c.Set("auth_plane", "console_session")
	})
	if code != http.StatusOK || !strings.Contains(body, "row-1") {
		t.Fatalf("console admin: got %d %s", code, body)
	}
	if !drv.called {
		t.Fatal("expected SQL execution for console admin")
	}
}

func TestProjectSQLQueryRejectsMissingSession(t *testing.T) {
	gs, drv := newSQLQueryAuthServer(t)
	code, body := callProjectSQLQuery(t, gs, "SELECT * FROM secret", nil)
	if code != http.StatusForbidden {
		t.Fatalf("missing session: got %d %s", code, body)
	}
	if drv.called {
		t.Fatal("unauthenticated caller executed SQL")
	}
}
