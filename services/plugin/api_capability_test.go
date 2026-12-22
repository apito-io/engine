package plugin

import (
	"strings"
	"testing"
)

func TestValidateAPICapabilities(t *testing.T) {
	ok := &APIContribution{
		REST:      []RESTOperation{{Method: "GET", Path: "/x", Capability: "settings.read"}, {Method: "GET", Path: "/open", Access: "public"}},
		Queries:   []APIOperation{{Name: "leads", Capability: "tenants.read"}},
		Mutations: []APIOperation{{Name: "noCap"}},
	}
	if err := ValidateAPICapabilities(ok); err != nil {
		t.Fatal(err)
	}
	bad := []*APIContribution{
		{REST: []RESTOperation{{Method: "GET", Path: "/x", Capability: "settings.everything"}}},
		{REST: []RESTOperation{{Method: "POST", Path: "/hook", Access: "public", Capability: "settings.write"}}},
		{Mutations: []APIOperation{{Name: "m", Capability: "nope"}}},
	}
	for i, api := range bad {
		if err := ValidateAPICapabilities(api); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	if err := SetPluginContributions("cap-bad", &Contributions{API: bad[0]}); err == nil || !strings.Contains(err.Error(), "unknown capability") {
		t.Fatalf("SetPluginContributions: %v", err)
	}
	if ContributionsFor("cap-bad") != nil {
		t.Fatal("refused contributions must not be kept")
	}
}

func TestCapabilitySurvivesRuntimeMerge(t *testing.T) {
	const id = "cap-merge"
	t.Cleanup(func() { _ = SetPluginContributions(id, nil) })
	if err := SetPluginContributions(id, &Contributions{API: &APIContribution{
		Scope:   "system",
		REST:    []RESTOperation{{Method: "GET", Path: "/leads", Access: "protected", Capability: "tenants.read"}},
		Queries: []APIOperation{{Name: "partnerLeads", Capability: "tenants.read"}},
	}}); err != nil {
		t.Fatal(err)
	}
	// The plugin registers the same operations at runtime (no capability there) plus one more.
	snap := &RuntimeAPISnapshot{
		Queries: []APIOperation{{Name: "partnerLeads"}, {Name: "extra", Capability: "settings.write"}},
		REST:    []RESTOperation{{Method: "GET", Path: "/leads"}, {Method: "POST", Path: "/other"}},
	}
	MergeRuntimeContributions(id, snap)
	MergeRuntimeContributions(id, snap) // hot reload: still there
	if got := RESTCapability(id, "get", "/leads"); got != "tenants.read" {
		t.Fatalf("rest capability = %q", got)
	}
	if got := RESTCapability(id, "POST", "/other"); got != "" {
		t.Fatalf("undeclared route got %q", got)
	}
	caps := GraphQLCapabilities(id)
	if caps["partnerLeads"] != "tenants.read" || caps["extra"] != "" {
		t.Fatalf("graphql capabilities = %v (a plugin can't add one at runtime)", caps)
	}
}
