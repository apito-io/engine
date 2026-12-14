package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/resolver"
	"github.com/apito-io/open_driver/cache/memory"
	"github.com/labstack/echo/v4"
)

func newCacheInfoController(t *testing.T) *GraphCtrl {
	t.Helper()
	cache, err := memory.GetMemoryCacheDriver(&models.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.Put(context.Background(), "proj_a#post", "cached"); err != nil {
		t.Fatal(err)
	}
	return &GraphCtrl{
		gqlServer: &resolver.GraphQLServer{
			ProjectCache: cache,
		},
	}
}

func callCacheList(t *testing.T, gc *GraphCtrl, setup func(echo.Context)) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/system/cache/list", nil)
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	if setup != nil {
		setup(c)
	}
	if err := gc.GetSystemCacheInfo(c); err != nil {
		t.Fatalf("handler: %v", err)
	}
	return rec.Code, rec.Body.String()
}

func TestGetSystemCacheInfoRejectsUnauthorizedAndKeys(t *testing.T) {
	gc := newCacheInfoController(t)
	cases := map[string]func(echo.Context){
		"unauthenticated": nil,
		"project_api_key_admin": func(c echo.Context) {
			c.Set("auth_plane", "project_api_key")
			c.Set("role", "admin")
			c.Set("is_super_admin", true)
		},
		"reader_app_user_x_apito_key": func(c echo.Context) {
			c.Set("auth_plane", "project_api_key")
			c.Set("is_project_user", true)
			c.Set("role", "reader")
		},
		"app_user_even_if_super_admin_flag": func(c echo.Context) {
			c.Set("is_project_user", true)
			c.Set("is_super_admin", true)
		},
		"regular_project_admin_console": func(c echo.Context) {
			c.Set("auth_plane", "console_session")
			c.Set("role", "admin")
			c.Set("is_super_admin", false)
		},
		"non_super_admin_access_token": func(c echo.Context) {
			c.Set("auth_plane", "access_token")
			c.Set("role", "admin")
			c.Set("is_super_admin", false)
		},
		"false_string_super_admin": func(c echo.Context) {
			c.Set("auth_plane", "console_session")
			c.Set("is_super_admin", "false")
		},
	}
	for name, setup := range cases {
		code, body := callCacheList(t, gc, setup)
		if code != http.StatusForbidden {
			t.Fatalf("%s: got %d %s", name, code, body)
		}
		if strings.Contains(body, "proj_a#post") {
			t.Fatalf("%s leaked cache keys: %s", name, body)
		}
	}
}

func TestGetSystemCacheInfoAllowsSuperAdminReturns200(t *testing.T) {
	gc := newCacheInfoController(t)
	code, body := callCacheList(t, gc, func(c echo.Context) {
		c.Set("auth_plane", "console_session")
		c.Set("user", "super_1")
		c.Set("is_super_admin", true)
	})
	if code != http.StatusOK {
		t.Fatalf("super-admin: got %d %s", code, body)
	}
	if !strings.Contains(body, "proj_a#post") {
		t.Fatalf("expected cache keys in body, got %s", body)
	}
}
