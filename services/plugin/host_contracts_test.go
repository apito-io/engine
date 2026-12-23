package plugin

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func sellerFields() []RecordFieldContribution {
	return []RecordFieldContribution{
		{Entity: "tenant", Key: "seller", Label: "Seller", Type: "select", Options: &RecordFieldOptions{REST: "/seller/options"}, ListColumn: true, Filter: true},
		{Entity: "subscription", Key: "seller", Label: "Seller", Type: "select", Options: &RecordFieldOptions{REST: "/seller/options"}},
		{Entity: "subscription", Key: "approval", Label: "Approval", Type: "text", ReadOnly: true},
		{Entity: "subscription", Key: "tier", Label: "Tier", Type: "select", Options: &RecordFieldOptions{Values: []RecordFieldOption{{Value: "a"}, {Value: "b"}}}},
		{Entity: "subscription", Key: "share", Label: "Share", Type: "number"},
	}
}

func TestRecordFieldsValidation(t *testing.T) {
	cases := []struct {
		name   string
		fields []RecordFieldContribution
		want   string
	}{
		{"ok", sellerFields(), ""},
		{"bad entity", []RecordFieldContribution{{Entity: "Ten ant", Key: "k", Label: "K", Type: "text"}}, "entity"},
		{"bad key", []RecordFieldContribution{{Entity: "tenant", Key: "9k", Label: "K", Type: "text"}}, "key"},
		{"dup", []RecordFieldContribution{{Entity: "tenant", Key: "k", Label: "K", Type: "text"}, {Entity: "tenant", Key: "k", Label: "K", Type: "text"}}, "twice"},
		{"no label", []RecordFieldContribution{{Entity: "tenant", Key: "k", Type: "text"}}, "label"},
		{"bad type", []RecordFieldContribution{{Entity: "tenant", Key: "k", Label: "K", Type: "json"}}, "not supported"},
		{"select without options", []RecordFieldContribution{{Entity: "tenant", Key: "k", Label: "K", Type: "select"}}, "options"},
		{"relative rest", []RecordFieldContribution{{Entity: "tenant", Key: "k", Label: "K", Type: "select", Options: &RecordFieldOptions{REST: "opts"}}}, "route path"},
	}
	for _, tc := range cases {
		err := ValidateRecordFields(NormalizeRecordFields(tc.fields))
		if tc.want == "" && err != nil {
			t.Fatalf("%s: unexpected error %v", tc.name, err)
		}
		if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("%s: want error containing %q, got %v", tc.name, tc.want, err)
		}
	}
}

func TestRecordFieldValues(t *testing.T) {
	const pid = "hc-test-seller"
	if err := SetPluginContributions(pid, &Contributions{RecordFields: sellerFields()}); err != nil {
		t.Fatal(err)
	}
	defer SetPluginContributions(pid, nil)

	if got := RecordFieldsFor("tenant"); len(got) != 1 || got[0].PluginID != pid || got[0].Field.Key != "seller" {
		t.Fatalf("RecordFieldsFor(tenant) = %+v", got)
	}
	if got := RecordFieldsFor("subscription"); len(got) != 4 {
		t.Fatalf("RecordFieldsFor(subscription) = %d fields", len(got))
	}

	ok := RecordFieldValues{pid: {"seller": "p1", "tier": "a", "share": 12.5}}
	if err := ValidateRecordFieldValues("subscription", ok, nil); err != nil {
		t.Fatalf("valid values refused: %v", err)
	}
	bad := map[string]RecordFieldValues{
		"undeclared plugin": {"other": {"x": "y"}},
		"undeclared key":    {pid: {"nope": "y"}},
		"wrong entity":      {pid: {"tier": "a", "seller": "p"}}, // tenant has no tier
		"not a choice":      {pid: {"tier": "c"}},
		"not a number":      {pid: {"share": "12"}},
		"read-only":         {pid: {"approval": "x"}},
	}
	for name, v := range bad {
		entity := "subscription"
		if name == "wrong entity" {
			entity = "tenant"
		}
		if err := ValidateRecordFieldValues(entity, v, nil); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
	if err := ValidateRecordFieldValues("subscription", RecordFieldValues{pid: {"approval": "x"}}, func(p string) bool { return p == pid }); err != nil {
		t.Fatalf("owner may write its read-only field: %v", err)
	}

	merged := MergeRecordFieldValues(
		RecordFieldValues{pid: {"seller": "p1", "tier": "a"}, "gone-plugin": {"k": "v"}},
		RecordFieldValues{pid: {"tier": nil, "share": 3.0}},
	)
	if merged[pid]["seller"] != "p1" || merged[pid]["share"] != 3.0 || merged[pid]["tier"] != nil || merged["gone-plugin"]["k"] != "v" {
		t.Fatalf("merge = %+v", merged)
	}
	if MergeRecordFieldValues(RecordFieldValues{pid: {"seller": "p"}}, RecordFieldValues{pid: {"seller": nil}}) != nil {
		t.Fatal("clearing the last field should drop the record's plugin fields")
	}

	parsed, err := ParseRecordFieldValues(`{"` + pid + `": {"seller": "p9"}}`)
	if err != nil || parsed[pid]["seller"] != "p9" {
		t.Fatalf("ParseRecordFieldValues(json string) = %+v, %v", parsed, err)
	}
	if _, err := ParseRecordFieldValues([]interface{}{1}); err == nil {
		t.Fatal("a list is not plugin fields")
	}
}

func TestBillingContributionValidation(t *testing.T) {
	good := &BillingContribution{ContractVersion: 1, Handler: "billing_check", On: []string{"subscription.create", "subscription.*"}}
	if err := ValidateBillingContribution(good); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*BillingContribution{
		"version":   {ContractVersion: 2, Handler: "h", On: []string{"a.b"}},
		"handler":   {ContractVersion: 1, Handler: "bad handler", On: []string{"a.b"}},
		"no on":     {ContractVersion: 1, Handler: "h"},
		"bad on":    {ContractVersion: 1, Handler: "h", On: []string{"create"}},
		"too long":  {ContractVersion: 1, Handler: "h", On: []string{"a.b"}, TimeoutMS: 60000},
		"negative":  {ContractVersion: 1, Handler: "h", On: []string{"a.b"}, TimeoutMS: -1},
		"bad chars": {ContractVersion: 1, Handler: "h", On: []string{"a.B"}},
	} {
		if err := ValidateBillingContribution(c); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
	if !good.Covers("subscription.update") || good.Covers("tenant.update") {
		t.Fatal("Covers does not follow family patterns")
	}
	if (&BillingContribution{}).Timeout() != billingTimeoutDefault {
		t.Fatal("default timeout")
	}
}

func TestRunBillingChecks(t *testing.T) {
	setChecker := func(id string) {
		t.Helper()
		if err := SetPluginContributions(id, &Contributions{Billing: &BillingContribution{ContractVersion: 1, Handler: "check", On: []string{"subscription.*"}}}); err != nil {
			t.Fatal(err)
		}
	}
	setChecker("hc-a")
	setChecker("hc-b")
	defer SetPluginContributions("hc-a", nil)
	defer SetPluginContributions("hc-b", nil)

	req := BillingCheckRequest{Action: "subscription.create", ProjectID: "p1", PatchKeys: []string{"custom_monthly_amount"}}
	answers := map[string]map[string]interface{}{}
	var calls []string
	call := func(ctx context.Context, pid, handler string, args map[string]interface{}, timeout time.Duration) (map[string]interface{}, error) {
		calls = append(calls, pid)
		if handler != "check" || args["check"].(map[string]interface{})["action"] != "subscription.create" {
			t.Fatalf("bad call %s %v", handler, args)
		}
		if a, ok := answers[pid]; ok {
			if a == nil {
				return nil, errors.New("plugin down")
			}
			return a, nil
		}
		return map[string]interface{}{"decision": "allow"}, nil
	}

	out, err := RunBillingChecks(context.Background(), req, nil, nil, call)
	if err != nil || !out.Allowed || strings.Join(calls, ",") != "hc-a,hc-b" {
		t.Fatalf("all allow: %+v %v calls=%v", out, err, calls)
	}

	answers["hc-a"] = map[string]interface{}{"decision": "allow", "patch": map[string]interface{}{"custom_monthly_amount": 900.0}, "plugin_fields": map[string]interface{}{"approval": "r1"}}
	out, err = RunBillingChecks(context.Background(), req, nil, nil, call)
	if err != nil || !out.Allowed || out.Patch["custom_monthly_amount"] != 900.0 || out.PluginFields["hc-a"]["approval"] != "r1" {
		t.Fatalf("patch: %+v %v", out, err)
	}

	answers["hc-b"] = map[string]interface{}{"decision": "allow", "patch": map[string]interface{}{"custom_monthly_amount": 800.0}}
	if _, err := RunBillingChecks(context.Background(), req, nil, nil, call); err == nil || !strings.Contains(err.Error(), "disagree") {
		t.Fatalf("conflicting patches should fail, got %v", err)
	}

	answers["hc-b"] = map[string]interface{}{"decision": "allow", "patch": map[string]interface{}{"plan": "gold"}}
	if _, err := RunBillingChecks(context.Background(), req, nil, nil, call); err == nil || !strings.Contains(err.Error(), "may not set") {
		t.Fatalf("a key outside PatchKeys should fail, got %v", err)
	}

	answers["hc-b"] = map[string]interface{}{"decision": "deny", "message": "Price is below the minimum."}
	out, _ = RunBillingChecks(context.Background(), req, nil, nil, call)
	if out.Allowed || out.DeniedBy != "hc-b" || out.Message != "Price is below the minimum." {
		t.Fatalf("deny: %+v", out)
	}

	answers["hc-b"] = map[string]interface{}{}
	out, _ = RunBillingChecks(context.Background(), req, nil, nil, call)
	if out.Allowed || !strings.Contains(out.Message, "no decision") {
		t.Fatalf("a missing decision refuses: %+v", out)
	}

	answers["hc-b"] = nil // down
	out, _ = RunBillingChecks(context.Background(), req, func(string) bool { return false }, nil, call)
	if !out.Allowed {
		t.Fatalf("a plugin that is down and not involved is skipped: %+v", out)
	}
	out, _ = RunBillingChecks(context.Background(), req, func(p string) bool { return p == "hc-b" }, nil, call)
	if out.Allowed || out.DeniedBy != "hc-b" || !strings.Contains(out.Message, "not answering") {
		t.Fatalf("a plugin that is down and involved refuses: %+v", out)
	}
	calls = nil
	out, _ = RunBillingChecks(context.Background(), req, func(p string) bool { return p == "hc-b" }, func(p string) bool { return p != "hc-b" }, call)
	if !out.Allowed || strings.Join(calls, ",") != "hc-a" {
		t.Fatalf("a plugin not activated in the project is never asked, even when involved: %+v calls=%v", out, calls)
	}

	calls = nil
	if _, err := RunBillingChecks(context.Background(), BillingCheckRequest{Action: "tenant.update"}, nil, nil, call); err != nil || len(calls) != 0 {
		t.Fatalf("no plugin covers tenant.update, calls=%v err=%v", calls, err)
	}
}

func TestLockBillingTarget(t *testing.T) {
	unlock := LockBillingTarget("subscription:s1")
	done := make(chan struct{})
	go func() {
		LockBillingTarget("subscription:s1")()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("second lock should wait")
	case <-time.After(30 * time.Millisecond):
	}
	unlock()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("second lock never got the target")
	}
}

func TestEngineAccess(t *testing.T) {
	if err := ValidateEngineAccess(NormalizeEngineAccess(&EngineAccessContribution{Capabilities: []string{" tenants.write", "tenants.read", "tenants.read"}})); err != nil {
		t.Fatal(err)
	}
	if got := NormalizeEngineAccess(&EngineAccessContribution{Capabilities: []string{"tenants.write", "tenants.read", "tenants.read"}}).Capabilities; strings.Join(got, ",") != "tenants.read,tenants.write" {
		t.Fatalf("normalize = %v", got)
	}
	for name, caps := range map[string][]string{"empty": nil, "unknown": {"partners.read"}, "danger": {"tenants.delete"}} {
		if err := ValidateEngineAccess(&EngineAccessContribution{Capabilities: caps}); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
	const pid = "hc-test-access"
	if err := SetPluginContributions(pid, &Contributions{EngineAccess: &EngineAccessContribution{Capabilities: []string{"tenants.read"}}}); err != nil {
		t.Fatal(err)
	}
	defer SetPluginContributions(pid, nil)
	if got := EngineAccessFor(pid); len(got) != 1 || got[0] != "tenants.read" {
		t.Fatalf("EngineAccessFor = %v", got)
	}
	if err := SetPluginContributions("hc-test-bad", &Contributions{EngineAccess: &EngineAccessContribution{Capabilities: []string{"tenants.delete"}}}); err == nil {
		t.Fatal("a danger capability must refuse the whole contribution")
	}
	if ContributionsFor("hc-test-bad") != nil {
		t.Fatal("a refused contribution must not be stored")
	}
}

func TestNormalizeNavAreas(t *testing.T) {
	out := NormalizeContributions(&Contributions{UI: &UIContribution{
		Navigation: []NavPlacement{
			{After: "storage", Group: "x"},
			{Area: "Workspace", Group: "billing", After: "subscriptions", Before: "Bad Key!"},
			{Area: "elsewhere", Label: "dropped"},
			{Area: "console", After: "subscriptions"},
		},
		Settings: []SettingsSurface{{Group: "monetization"}, {Group: "no spaces"}},
	}})
	nav := out.UI.Navigation
	if len(nav) != 3 {
		t.Fatalf("want 3 nav entries, got %+v", nav)
	}
	if nav[0].Area != NavAreaConsole || nav[0].After != "storage" || nav[0].Group != "x" {
		t.Fatalf("console default: %+v", nav[0])
	}
	if nav[1].Area != NavAreaWorkspace || nav[1].Group != "billing" || nav[1].After != "subscriptions" || nav[1].Before != "" {
		t.Fatalf("workspace: %+v", nav[1])
	}
	if nav[2].After != "" {
		t.Fatalf("console anchors stay allowlisted: %+v", nav[2])
	}
	if out.UI.Settings[0].Group != "monetization" || out.UI.Settings[1].Group != "" {
		t.Fatalf("settings groups: %+v", out.UI.Settings)
	}
}
