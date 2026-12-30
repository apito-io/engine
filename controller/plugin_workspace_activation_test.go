package controller

import (
	"testing"

	"github.com/apito-io/engine/models"
	pluginService "github.com/apito-io/engine/services/plugin"
	"github.com/apito-io/types/protobuff"
)

func TestHasWorkspaceNavNeedsAVisibleWorkspaceEntry(t *testing.T) {
	nav := func(items ...pluginService.NavPlacement) *pluginService.Contributions {
		return &pluginService.Contributions{UI: &pluginService.UIContribution{Navigation: items}}
	}
	cases := []struct {
		name string
		in   *pluginService.Contributions
		want bool
	}{
		{"nil", nil, false},
		{"no ui", &pluginService.Contributions{}, false},
		{"console only", nav(pluginService.NavPlacement{Area: "console", Label: "EPS"}), false},
		{"workspace", nav(pluginService.NavPlacement{Area: "workspace", Group: "billing", Label: "Partners"}), true},
		{"workspace hidden", nav(pluginService.NavPlacement{Area: "workspace", Hidden: true}), false},
		{"workspace settings", nav(pluginService.NavPlacement{Area: "workspace", Settings: true}), false},
		{"workspace any case", nav(pluginService.NavPlacement{Area: " Workspace "}), true},
	}
	for _, tc := range cases {
		if got := hasWorkspaceNav(tc.in); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestActivatedInAnyCountsOnlyTheGivenProjects(t *testing.T) {
	on := &models.SavedPluginDetails{ID: "hc-partner-plugin", Enable: true}
	off := &models.SavedPluginDetails{ID: "hc-partner-plugin", ActivateStatus: protobuff.PluginActivateStatus_PLUGIN_ACTIVATE_STATUS_DEACTIVATED}
	eps := &models.SavedPluginDetails{ID: "hc-eps-payment-plugin", Enable: true}
	ids := []string{"hc-partner-plugin", "hc-webhook-plugin"}

	got := activatedInAny([]*models.Project{
		{ID: "project-a", Plugins: []*models.SavedPluginDetails{eps}},
		{ID: "project-b", Plugins: []*models.SavedPluginDetails{on}},
	}, ids)
	if !got["hc-partner-plugin"] || got["hc-webhook-plugin"] || got["hc-eps-payment-plugin"] {
		t.Fatalf("one project with the plugin on should count, ids outside the list never: %v", got)
	}

	got = activatedInAny([]*models.Project{
		{ID: "project-a", Plugins: []*models.SavedPluginDetails{eps}},
		{ID: "project-b", Plugins: []*models.SavedPluginDetails{off}},
		nil,
	}, ids)
	if got["hc-partner-plugin"] {
		t.Fatalf("a deactivated plugin must not count: %v", got)
	}
	if len(activatedInAny(nil, ids)) != 0 {
		t.Fatal("no projects, nothing activated")
	}
}
