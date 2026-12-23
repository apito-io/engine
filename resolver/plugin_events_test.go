package resolver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/apito-io/engine/events"
	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/services/payment"
	pluginService "github.com/apito-io/engine/services/plugin"
	"github.com/labstack/echo/v4"
)

type countingBus struct {
	mu        sync.Mutex
	published []*events.Event
}

func (b *countingBus) Publish(_ context.Context, e *events.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.published = append(b.published, e)
	return nil
}
func (b *countingBus) Subscribe(context.Context, events.Subscription) (func() error, error) {
	return func() error { return nil }, nil
}
func (b *countingBus) Close() error { return nil }

func setEventsPlugin(t *testing.T, id string, c *pluginService.EventsContribution, caps ...string) {
	t.Helper()
	pluginService.SetPluginCapabilities(id, caps)
	if c != nil {
		if err := pluginService.SetPluginContributions(id, pluginService.NormalizeContributions(&pluginService.Contributions{Events: c})); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		pluginService.SetPluginCapabilities(id, nil)
		_ = pluginService.SetPluginContributions(id, nil)
	})
}

func TestSubscriptionForNewAndLegacyPlugins(t *testing.T) {
	setEventsPlugin(t, "hc-ev-system", &pluginService.EventsContribution{ContractVersion: 1, Handler: "on_event", Subscribe: []string{"invoice.*", "plugin.status_changed"}})
	setEventsPlugin(t, "hc-ev-project", &pluginService.EventsContribution{ContractVersion: 1, Handler: "on_event", Subscribe: []string{"document.*"}}, pluginService.CapProjectREST)
	setEventsPlugin(t, "hc-ev-legacy", nil, pluginService.CapEventSink, pluginService.CapProjectREST)

	sys, ok := subscriptionFor("hc-ev-system")
	if !ok || sys.scope != pluginService.EventScopeSystem || sys.legacy || strings.Join(sys.patterns, ",") != "invoice.*,plugin.status_changed" {
		t.Fatalf("%+v", sys)
	}
	proj, ok := subscriptionFor("hc-ev-project")
	if !ok || proj.scope != pluginService.EventScopeProject {
		t.Fatalf("a plugin that needs project activation listens per project: %+v", proj)
	}
	leg, ok := subscriptionFor("hc-ev-legacy")
	if !ok || !leg.legacy || leg.handler != legacyEventSinkHandler || leg.scope != pluginService.EventScopeProject {
		t.Fatalf("%+v", leg)
	}
	if _, ok := subscriptionFor("hc-ev-none"); ok {
		t.Fatal("a plugin without events must not subscribe")
	}
}

func TestLegacyArgsKeepOldNamesAndPayloads(t *testing.T) {
	legacy := pluginSubscription{legacy: true, handler: legacyEventSinkHandler}
	doc := events.New(events.DocumentCreated, map[string]interface{}{"model": "orders", "change": "CREATED", "id": "1", "document": map[string]interface{}{"total": 5}})
	args := pluginEventArgs(legacy, doc, 1)
	if len(args) != 2 || args[0]["event"] != "publish" || args[1]["event"] != "order" {
		t.Fatalf("%v", args)
	}
	payload := args[0]["payload"].(map[string]interface{})
	if payload["change_event"] != "CREATED" || payload["model"] != "orders" || payload["id"] != "1" {
		t.Fatalf("%v", payload)
	}
	if a := pluginEventArgs(legacy, events.New(events.DocumentUpdated, map[string]interface{}{"model": "patient"}), 1); len(a) != 1 {
		t.Fatalf("non-order models send publish only: %v", a)
	}
	if a := pluginEventArgs(legacy, events.New(events.UserSignedUp, map[string]interface{}{"user": "u"}), 1); a[0]["event"] != "signup" {
		t.Fatalf("%v", a)
	}
	if a := pluginEventArgs(legacy, events.New(events.ErrorRaised, nil), 1); a[0]["event"] != "error" {
		t.Fatalf("%v", a)
	}
	if a := pluginEventArgs(legacy, events.New("invoice.paid", nil), 1); a != nil {
		t.Fatalf("legacy plugins get no new types: %v", a)
	}
	modern := pluginEventArgs(pluginSubscription{handler: "on_event"}, doc, 3)
	env, _ := modern[0]["event"].(map[string]interface{})
	if len(modern) != 1 || env["type"] != events.DocumentCreated || env["id"] != doc.ID || modern[0]["attempt"] != 3 {
		t.Fatalf("%v", modern)
	}
}

func TestDocumentEventType(t *testing.T) {
	for in, want := range map[string]string{"CREATED": events.DocumentCreated, "updated": events.DocumentUpdated, "DELETED": events.DocumentDeleted, "MOVED": ""} {
		if got := documentEventType(in); got != want {
			t.Fatalf("%s: %s", in, got)
		}
	}
}

func TestPublishSkipsEventsNobodyListensTo(t *testing.T) {
	bus := &countingBus{}
	s := &GraphQLServer{}
	s.pluginEvents = newPluginEventHub(s, bus)

	s.PublishProjectEvent(context.Background(), "unit_none.happened", "p1", nil)
	if len(bus.published) != 0 {
		t.Fatal("published an event with no listener")
	}

	_ = events.RegisterType("unit_sys.happened", events.ScopeSystem, "")
	setEventsPlugin(t, "hc-ev-pub", &pluginService.EventsContribution{ContractVersion: 1, Handler: "on_event", Subscribe: []string{"unit_sys.*"}})
	s.PublishProjectEvent(context.WithValue(context.Background(), "user_id", "u9"), "unit_sys.happened", "", map[string]interface{}{"n": 1})
	if len(bus.published) != 1 {
		t.Fatalf("system plugin listener: published %d", len(bus.published))
	}
	e := bus.published[0]
	if e.ID == "" || e.Actor != "u9" || e.Version != events.EnvelopeVersion || e.Data["n"] != float64(1) {
		t.Fatalf("%+v", e)
	}
}

func TestProjectPluginNeedsActivation(t *testing.T) {
	bus := &countingBus{}
	s := &GraphQLServer{}
	s.pluginEvents = newPluginEventHub(s, bus)
	setEventsPlugin(t, "hc-ev-proj2", &pluginService.EventsContribution{ContractVersion: 1, Handler: "on_event", Subscribe: []string{"document.*"}}, pluginService.CapProjectREST)
	sub, _ := subscriptionFor("hc-ev-proj2")
	e := events.New(events.DocumentCreated, nil)
	e.ProjectID = "p1"
	// No project cache: the plugin is not activated anywhere, so nothing is delivered or published.
	if s.pluginEvents.eligible(context.Background(), "hc-ev-proj2", sub, e) {
		t.Fatal("not activated in p1")
	}
	s.PublishEvent(context.Background(), e)
	if len(bus.published) != 0 {
		t.Fatal("published for a project where the plugin is off")
	}
	sysType := events.New(events.PluginStatusChanged, nil)
	sysType.ProjectID = "p1"
	if s.pluginEvents.eligible(context.Background(), "hc-ev-proj2", sub, sysType) {
		t.Fatal("a project plugin activated nowhere gets no system events")
	}
}

func TestProjectPluginGetsSystemEventsWhileActivatedSomewhere(t *testing.T) {
	bus := &countingBus{}
	s := &GraphQLServer{}
	s.pluginEvents = newPluginEventHub(s, bus)
	active := map[string]bool{}
	s.activatedAnywhereFn = func(_ context.Context, id string) bool { return active[id] }
	_ = events.RegisterType("unit_org.changed", events.ScopeSystem, "")
	setEventsPlugin(t, "hc-ev-proj3", &pluginService.EventsContribution{ContractVersion: 1, Handler: "on_event", Subscribe: []string{"unit_org.*", "document.*"}, Scope: pluginService.EventScopeProject})
	sub, _ := subscriptionFor("hc-ev-proj3")
	e := events.New("unit_org.changed", nil)
	if s.pluginEvents.eligible(context.Background(), "hc-ev-proj3", sub, e) {
		t.Fatal("activated nowhere: no system events")
	}
	s.PublishEvent(context.Background(), e)
	if len(bus.published) != 0 {
		t.Fatal("published a system event nobody active listens to")
	}
	active["hc-ev-proj3"] = true
	if !s.pluginEvents.eligible(context.Background(), "hc-ev-proj3", sub, e) {
		t.Fatal("activated in a project: subscribed system events are delivered")
	}
	s.PublishEvent(context.Background(), e)
	if len(bus.published) != 1 {
		t.Fatalf("published %d", len(bus.published))
	}
	doc := events.New(events.DocumentCreated, nil)
	doc.ProjectID = "p9"
	if s.pluginEvents.eligible(context.Background(), "hc-ev-proj3", sub, doc) {
		t.Fatal("project events still need activation in that project")
	}
}

func TestHandleRecordsRetryingWhenPluginIsDown(t *testing.T) {
	s := &GraphQLServer{}
	s.pluginEvents = newPluginEventHub(s, &countingBus{})
	sub := pluginSubscription{handler: "on_event", scope: pluginService.EventScopeSystem, patterns: []string{"*"}}
	e := events.New("invoice.paid", nil)
	err := s.pluginEvents.handle(context.Background(), "hc-ev-down", sub, &events.Delivery{Event: e, Attempt: 1})
	if err == nil {
		t.Fatal("a stopped plugin must fail so the bus retries")
	}
	rec := s.pluginEvents.recentFor("hc-ev-down", "")
	if len(rec) != 1 || rec[0].Result != deliveryRetrying || rec[0].NextAt == "" {
		t.Fatalf("%+v", rec)
	}
	_ = s.pluginEvents.handle(context.Background(), "hc-ev-down", sub, &events.Delivery{Event: e, Attempt: 6})
	if rec := s.pluginEvents.recentFor("hc-ev-down", ""); rec[0].Result != deliveryFailed {
		t.Fatalf("%+v", rec[0])
	}
}

func TestFailedDeliveriesListRetryDiscard(t *testing.T) {
	s := &GraphQLServer{}
	h := newPluginEventHub(s, &countingBus{})
	s.pluginEvents = h
	ctx := context.Background()
	mk := func(project string) *events.Event {
		e := events.New("invoice.paid", nil)
		e.ProjectID = project
		return e
	}
	a, b, c := mk("p1"), mk("p1"), mk("p2")
	for _, e := range []*events.Event{a, b, c} {
		h.recordFailure(ctx, "hc-ev-f", &events.Delivery{Event: e, Attempt: 6}, errors.New("down"))
	}
	h.recordFailure(ctx, "hc-ev-f", &events.Delivery{Event: a, Attempt: 6}, errors.New("again")) // same event replaces
	if got := h.failedFor(ctx, "hc-ev-f", "p1"); len(got) != 2 || got[0].Event.ID != a.ID || got[0].Error != "again" {
		t.Fatalf("%+v", got)
	}
	if got := h.failedFor(ctx, "hc-ev-f", "p2"); len(got) != 1 {
		t.Fatalf("project filter: %+v", got)
	}
	if n := len(h.takeFailed(ctx, "hc-ev-f", "p1", []string{b.ID})); n != 1 {
		t.Fatalf("discard one: %d", n)
	}
	if n := len(h.takeFailed(ctx, "hc-ev-f", "p1", nil)); n != 1 {
		t.Fatalf("discard the rest of p1: %d", n)
	}
	if got := h.failedFor(ctx, "hc-ev-f", ""); len(got) != 1 || got[0].Event.ProjectID != "p2" {
		t.Fatalf("p2 must stay: %+v", got)
	}
}

func TestPaymentEvents(t *testing.T) {
	after := &models.PaymentTransaction{ID: "tx1", ProjectID: "p1", Status: payment.StatusSucceeded, Amount: "10", VerifiedAmount: "10.00", Currency: "BDT", MetadataJSON: `{"phone":"x"}`}
	if paymentEventType(after) != events.PaymentSucceeded {
		t.Fatal("succeeded")
	}
	for _, st := range []string{payment.StatusFailed, payment.StatusCanceled, payment.StatusExpired} {
		if paymentEventType(&models.PaymentTransaction{Status: st}) != events.PaymentFailed {
			t.Fatalf("%s", st)
		}
	}
	if paymentEventType(&models.PaymentTransaction{Status: payment.StatusPending}) != "" {
		t.Fatal("pending is not an event")
	}
	data := paymentEventData(&models.PaymentTransaction{Status: payment.StatusPending}, after)
	if data["amount"] != "10.00" || data["previous_status"] != payment.StatusPending {
		t.Fatalf("%v", data)
	}
	if _, leaked := data["metadata_json"]; leaked {
		t.Fatal("customer metadata must not reach plugins")
	}
}

func TestPluginDataDir(t *testing.T) {
	base := t.TempDir()
	s := &GraphQLServer{Cfg: &models.Config{DefaultDatabaseDir: base}}
	dir, err := s.pluginDataDir("hc-webhook-plugin")
	if err != nil || dir != filepath.Join(base, "plugin-data", "hc-webhook-plugin") {
		t.Fatalf("%q %v", dir, err)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		t.Fatalf("folder not created: %v", err)
	}
	for _, bad := range []string{"../x", "a/b", "", ".hidden", "a..b"} {
		if _, err := s.pluginDataDir(bad); err == nil {
			t.Fatalf("%q must be refused", bad)
		}
	}
	if dir, err := (&GraphQLServer{}).pluginDataDir("x"); dir != "" || err != nil {
		t.Fatal("no config: no folder")
	}
}

func TestAttachPluginRESTCaller(t *testing.T) {
	e := echo.New()
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
	c.Set("auth_plane", "console_session")
	c.Set("role", "admin")
	data := map[string]interface{}{}
	attachPluginRESTCaller(data, c)
	if data["caller_auth_plane"] != "console_session" || data["caller_role"] != "admin" || data["caller_is_project_user"] != false {
		t.Fatalf("%v", data)
	}
	c.Set("is_project_user", true)
	attachPluginRESTCaller(data, c)
	if data["caller_is_project_user"] != true {
		t.Fatal("project user flag")
	}
}

type unitDoc struct {
	ID   string                 `json:"id"`
	Data map[string]interface{} `json:"data"`
}

func TestDocumentEventCarriesRecordAndTenant(t *testing.T) {
	bus := &countingBus{}
	s := &GraphQLServer{Cfg: &models.Config{EventTenantHook: func(ctx context.Context) string {
		v, _ := ctx.Value("unit_tenant").(string)
		return v
	}}}
	s.pluginEvents = newPluginEventHub(s, bus)
	setEventsPlugin(t, "hc-ev-doc", &pluginService.EventsContribution{ContractVersion: 1, Handler: "on_event", Subscribe: []string{"document.*"}})

	ctx := context.WithValue(context.Background(), "unit_tenant", "t1")
	s.notifyDocumentEventSink(ctx, "p1", "food", "CREATED", "d1", &unitDoc{ID: "d1", Data: map[string]interface{}{"name": "Rice"}})
	var nilDoc *unitDoc
	s.notifyDocumentEventSink(ctx, "p1", "food", "DELETED", "d1", documentForEvent(nilDoc, &unitDoc{ID: "d1"}))
	if len(bus.published) != 2 {
		t.Fatalf("published %d", len(bus.published))
	}
	e := bus.published[0]
	doc, ok := e.Data["document"].(map[string]interface{})
	if !ok || doc["id"] != "d1" || doc["data"].(map[string]interface{})["name"] != "Rice" || e.TenantID != "t1" {
		t.Fatalf("created event: %+v", e)
	}
	if del, ok := bus.published[1].Data["document"].(map[string]interface{}); !ok || del["id"] != "d1" {
		t.Fatalf("deleted event should carry the removed record: %+v", bus.published[1].Data)
	}
}

func TestPatternDescription(t *testing.T) {
	for pat, want := range map[string]string{"*": "Every event.", "invoice.*": "Every invoice event.", "dead_letter.*": "Every dead letter event.", "x": ""} {
		if got := patternDescription(pat); got != want {
			t.Fatalf("%s: %q", pat, got)
		}
	}
}
