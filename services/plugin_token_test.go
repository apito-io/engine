package services

import (
	"context"
	"strings"
	"testing"

	"github.com/apito-io/engine/models"
)

func TestPluginTokenLifecycle(t *testing.T) {
	svc := &AccessTokenService{} // a plugin token never touches the store
	raw, err := MintPluginToken("hc-test", []string{"tenants.read"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, models.AccessTokenPrefix+"plugin_") || !IsAccessToken(raw) || !IsPluginToken(raw) {
		t.Fatalf("token shape %q", raw)
	}
	claims, p, err := svc.ValidateRaw(context.Background(), raw, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if p.PluginID != "hc-test" || claims.UserID != "plugin:hc-test" || len(p.Capabilities) != 1 || p.Capabilities[0] != "tenants.read" || claims.IsSuperAdmin {
		t.Fatalf("principal %+v claims %+v", p, claims)
	}
	// System GraphQL needs a role on every call; like user apt_ tokens, plugin tokens carry the
	// synthetic one and are limited by their capabilities.
	if claims.Role != "admin" {
		t.Fatalf("plugin token role = %q, want the access-token role \"admin\"", claims.Role)
	}

	// A wrong secret fails.
	bad := raw[:len(raw)-1] + "0"
	if bad == raw {
		bad = raw[:len(raw)-1] + "1"
	}
	if _, _, err := svc.ValidateRaw(context.Background(), bad, "", ""); err == nil {
		t.Fatal("a wrong secret must fail")
	}

	// Minting again replaces the previous token.
	raw2, _ := MintPluginToken("hc-test", []string{"tenants.read"})
	if _, _, err := svc.ValidateRaw(context.Background(), raw, "", ""); err == nil {
		t.Fatal("the previous token must stop working after a new launch")
	}
	if _, _, err := svc.ValidateRaw(context.Background(), raw2, "", ""); err != nil {
		t.Fatal(err)
	}

	// Project rule comes from the host.
	SetPluginProjectAuthorizer(func(_ context.Context, pluginID, projectID string) bool { return projectID == "p1" })
	defer SetPluginProjectAuthorizer(nil)
	_, p2, _ := svc.ValidateRaw(context.Background(), raw2, "", "")
	if err := svc.AuthorizeProject(context.Background(), p2, "p1"); err != nil {
		t.Fatalf("p1 should be allowed: %v", err)
	}
	if err := svc.AuthorizeProject(context.Background(), p2, "p2"); err == nil {
		t.Fatal("p2 should be refused")
	}
	if err := svc.AuthorizeTenant(p2, "p1", "t1"); err != nil {
		t.Fatalf("tenant grant all: %v", err)
	}

	RevokePluginToken("hc-test")
	if _, _, err := svc.ValidateRaw(context.Background(), raw2, "", ""); err == nil {
		t.Fatal("a revoked token must fail")
	}
	if _, err := MintPluginToken("hc-test", nil); err == nil {
		t.Fatal("a token without capabilities is refused")
	}
}
