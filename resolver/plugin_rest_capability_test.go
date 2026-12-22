package resolver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/services"
	pluginService "github.com/apito-io/engine/services/plugin"
	"github.com/apito-io/types/protobuff"
	"github.com/labstack/echo/v4"
)

func TestEnforcePluginRESTCapability(t *testing.T) {
	const id = "cap-rest-plugin"
	if err := pluginService.SetPluginContributions(id, &pluginService.Contributions{API: &pluginService.APIContribution{
		REST: []pluginService.RESTOperation{
			{Method: "POST", Path: "/endpoints", Access: "protected", Capability: "settings.write"},
			{Method: "GET", Path: "/open-to-all", Access: "protected"},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pluginService.SetPluginContributions(id, nil) })

	e := echo.New()
	call := func(path string, set func(c echo.Context)) int {
		rec := httptest.NewRecorder()
		c := e.NewContext(httptest.NewRequest(http.MethodPost, "/", nil), rec)
		set(c)
		method := http.MethodPost
		if path == "/open-to-all" {
			method = http.MethodGet
		}
		if err := enforcePluginRESTCapability(c, id, &protobuff.ThirdPartyRESTApi{Method: method, Path: path}); err != nil {
			t.Fatal(err)
		}
		if !c.Response().Committed {
			return http.StatusOK
		}
		return rec.Code
	}
	token := func(caps ...string) func(echo.Context) {
		return func(c echo.Context) {
			c.Set("auth_plane", "access_token")
			c.Set("access_principal", &models.AccessPrincipal{TokenID: "t", Capabilities: caps})
		}
	}
	cases := []struct {
		name string
		path string
		set  func(echo.Context)
		want int
	}{
		{"console member", "/endpoints", func(c echo.Context) { c.Set("auth_plane", "console_session") }, http.StatusOK},
		{"console JWT as bearer", "/endpoints", func(c echo.Context) { c.Set("auth_plane", "id_token_bearer") }, http.StatusOK},
		{"token with capability", "/endpoints", token("settings.write"), http.StatusOK},
		{"token without capability", "/endpoints", token("settings.read"), http.StatusForbidden},
		{"project API key", "/endpoints", func(c echo.Context) { c.Set("auth_plane", "project_api_key") }, http.StatusForbidden},
		{"app user", "/endpoints", func(c echo.Context) {
			c.Set("auth_plane", "id_token_bearer")
			c.Set("is_project_user", true)
		}, http.StatusForbidden},
		{"route without capability", "/open-to-all", func(c echo.Context) { c.Set("auth_plane", "project_api_key") }, http.StatusOK},
	}
	for _, tc := range cases {
		if got := call(tc.path, tc.set); got != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestAttachPluginRESTCallerKindAndCapabilities(t *testing.T) {
	e := echo.New()
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
	c.Set("auth_plane", "access_token")
	c.Set("access_principal", &models.AccessPrincipal{TokenID: "t", Capabilities: []string{"settings.read"}})
	data := map[string]interface{}{}
	attachPluginRESTCaller(data, c)
	caps, _ := data["caller_capabilities"].([]interface{})
	if data["caller_kind"] != pluginCallerAccessToken || len(caps) != 1 || caps[0] != "settings.read" {
		t.Fatalf("%v", data)
	}
	c2 := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
	c2.Set("auth_plane", "project_api_key")
	data = map[string]interface{}{}
	attachPluginRESTCaller(data, c2)
	if data["caller_kind"] != pluginCallerAPIKey || data["caller_capabilities"] != nil {
		t.Fatalf("%v", data)
	}
}

func TestIsPluginSystemFieldAndFieldCapabilities(t *testing.T) {
	s := &GraphQLServer{}
	s.mergePluginSystemFields("cap-sys", nil, nil)
	if s.IsPluginSystemField("query", "ext_x") {
		t.Fatal("nothing registered yet")
	}
	s.systemFieldOwners = map[string]string{"query:ext_x": "cap-sys"}
	if !s.IsPluginSystemField("query", "ext_x") || s.IsPluginSystemField("mutation", "ext_x") {
		t.Fatal("owner lookup")
	}
	// A plugin without system.graphql never gets field capabilities.
	services.SetPluginSystemFieldCapabilities("cap-sys", map[string]string{"ext_x": "settings.read"})
	registerPluginFieldCapabilities("cap-sys")
	t.Cleanup(func() { services.ClearPluginSystemFieldCapabilities("cap-sys") })
	if err := services.ValidateSystemGraphQLCapabilityBindings([]string{"ext_x"}); err == nil {
		t.Fatal("entries must be cleared for a plugin without system.graphql")
	}
}

func TestPluginRESTMountPath(t *testing.T) {
	const sys, proj = "mount-sys-plugin", "mount-proj-plugin"
	pluginService.SetPluginCapabilities(sys, []string{pluginService.CapSystemREST})
	pluginService.SetPluginCapabilities(proj, []string{pluginService.CapProjectREST})
	t.Cleanup(func() {
		pluginService.SetPluginCapabilities(sys, nil)
		pluginService.SetPluginCapabilities(proj, nil)
	})
	if got := pluginRESTMountPath(sys, "/partner/leads"); got != "/partner/leads" {
		t.Fatalf("system route = %q", got)
	}
	if got := pluginRESTMountPath(proj, "/endpoints"); got != "/mount-proj-plugin/endpoints" {
		t.Fatalf("project route = %q", got)
	}
	// The system route must be reachable through the catch-all.
	r := newPluginRESTRouter()
	r.register(sys, http.MethodGet, pluginRESTMountPath(sys, "/partner/leads"), func(c echo.Context) error { return c.String(http.StatusOK, "ok") })
	e := echo.New()
	rec := httptest.NewRecorder()
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/plugin/partner/leads", nil), rec)
	c.SetParamNames("*")
	c.SetParamValues("partner/leads")
	if err := r.dispatch(c); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("dispatch: %v %d", err, rec.Code)
	}
}

// A refused request must not reach the plugin: the handler stops once a guard has answered.
func TestPluginRESTHandlerStopsAfterAGuardAnswers(t *testing.T) {
	s := &GraphQLServer{} // no token service: the protected guard answers 401
	route := &protobuff.ThirdPartyRESTApi{Method: "POST", Path: "/guarded"}
	h := s.createPluginAPIHandler("hc-guard-test-plugin", route)
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/plugin/hc-guard-test-plugin/guarded", nil), rec)
	_ = h(c)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d", rec.Code)
	}
	if body := rec.Body.String(); strings.Count(body, `"code"`) != 1 {
		t.Fatalf("the plugin ran after the guard answered: %s", body)
	}
}
