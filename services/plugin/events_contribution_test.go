package plugin

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestEventsContributionValidation(t *testing.T) {
	ok := &EventsContribution{ContractVersion: 1, Handler: "on_event", Subscribe: []string{"invoice.paid", "document.*"}}
	if err := ValidateEventsContribution(ok); err != nil {
		t.Fatal(err)
	}
	bad := []*EventsContribution{
		{ContractVersion: 2, Handler: "on_event", Subscribe: []string{"invoice.paid"}},
		{ContractVersion: 1, Handler: "", Subscribe: []string{"invoice.paid"}},
		{ContractVersion: 1, Handler: "on event", Subscribe: []string{"invoice.paid"}},
		{ContractVersion: 1, Handler: "on_event"},
		{ContractVersion: 1, Handler: "on_event", Subscribe: []string{"invoice"}},
		{ContractVersion: 1, Handler: "on_event", Subscribe: []string{"*.paid"}},
		{ContractVersion: 1, Handler: "on_event", Subscribe: []string{"invoice.paid"}, Scope: "galaxy"},
	}
	for i, c := range bad {
		if err := ValidateEventsContribution(c); err == nil {
			t.Fatalf("case %d should be refused: %+v", i, c)
		}
	}
}

func TestEventsContributionFromYAMLAndRegistry(t *testing.T) {
	var c Contributions
	src := `
events:
  contract_version: 1
  handler: " on_event "
  subscribe: ["Invoice.Paid", "invoice.paid", "document.*"]
  scope: Project
`
	if err := yaml.Unmarshal([]byte(src), &c); err != nil {
		t.Fatal(err)
	}
	if err := SetPluginContributions("hc-events-test", NormalizeContributions(&c)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = SetPluginContributions("hc-events-test", nil) })
	got := EventsFor("hc-events-test")
	if got == nil || got.Handler != "on_event" || got.Scope != EventScopeProject || strings.Join(got.Subscribe, ",") != "invoice.paid,document.*" {
		t.Fatalf("%+v", got)
	}
	found := false
	for _, id := range EventPluginIDs() {
		found = found || id == "hc-events-test"
	}
	if !found {
		t.Fatal("plugin not listed")
	}

	broken := &Contributions{Events: &EventsContribution{ContractVersion: 1, Handler: "on_event", Subscribe: []string{"nope"}}}
	if err := SetPluginContributions("hc-events-broken", NormalizeContributions(broken)); err == nil {
		t.Fatal("a bad events block must fail the load")
	}
	if EventsFor("hc-events-broken") != nil {
		t.Fatal("a refused block must not be registered")
	}
}
