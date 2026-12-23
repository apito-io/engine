package resolver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/apito-io/engine/events"
	"github.com/apito-io/engine/interfaces"
	pluginService "github.com/apito-io/engine/services/plugin"
)

// Plugin event delivery: the engine publishes typed events (package events) and this hub hands
// each one to the plugins that subscribed to it in their manifest (contributions.events), or to
// plugins that only declare the older system.events capability (handler "event_sink").

const (
	pluginEventTimeout     = 30 * time.Second
	pluginEventRecentMax   = 50
	pluginEventFailedMax   = 500
	pluginEventSyncPeriod  = 30 * time.Second
	pluginEventKVKeyPrefix = "plugin_events:failed:"
	legacyEventSinkHandler = "event_sink"
)

// Delivery results shown in the console.
const (
	deliveryDelivered = "delivered"
	deliveryRetrying  = "retrying"
	deliveryFailed    = "failed"
)

// legacySinkPatterns are the events a system.events-only plugin used to receive.
var legacySinkPatterns = []string{"document.*", events.UserSignedUp, events.ErrorRaised}

var eventPublishErrors atomic.Int64

// PluginEventDelivery is one attempt, kept in memory for the console's "Recent deliveries".
type PluginEventDelivery struct {
	EventID   string `json:"event_id"`
	Type      string `json:"type"`
	ProjectID string `json:"project_id,omitempty"`
	At        string `json:"at"`
	Result    string `json:"result"`
	Attempt   int    `json:"attempt"`
	NextAt    string `json:"next_at,omitempty"`
	Error     string `json:"error,omitempty"`
	// TenantID and Data are the event's, so the console can show what was sent.
	TenantID string                 `json:"tenant_id,omitempty"`
	Data     map[string]interface{} `json:"data,omitempty"`
}

// PluginEventFailure is a delivery that ran out of tries. It is kept until retried or discarded.
type PluginEventFailure struct {
	Event    *events.Event `json:"event"`
	Attempts int           `json:"attempts"`
	Error    string        `json:"error"`
	FailedAt string        `json:"failed_at"`
}

type pluginEventSub struct {
	key   string
	unsub func() error
}

type pluginEventHub struct {
	s   *GraphQLServer
	bus events.Bus

	mu     sync.Mutex
	subs   map[string]*pluginEventSub
	recent map[string][]PluginEventDelivery

	failedMu  sync.Mutex
	failedMem map[string][]PluginEventFailure // used when there is no KV store

	startOnce sync.Once
	syncCh    chan struct{}
}

func newPluginEventHub(s *GraphQLServer, bus events.Bus) *pluginEventHub {
	return &pluginEventHub{
		s:         s,
		bus:       bus,
		subs:      map[string]*pluginEventSub{},
		recent:    map[string][]PluginEventDelivery{},
		failedMem: map[string][]PluginEventFailure{},
		syncCh:    make(chan struct{}, 1),
	}
}

// newEventBus uses the realtime transport's durable bus when it offers one, else memory.
func newEventBus(rt interfaces.RealtimeBus) events.Bus {
	if p, ok := rt.(events.Provider); ok && p != nil {
		bus, err := p.EventBus()
		if err == nil && bus != nil {
			log.Printf("[events] using the realtime transport's durable event bus")
			return bus
		}
		if err != nil {
			log.Printf("[events] durable event bus unavailable, using memory: %v", err)
		}
	}
	return events.NewMemoryBus()
}

// start runs the subscription sync loop once per server.
func (h *pluginEventHub) start() {
	if h == nil {
		return
	}
	h.startOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(pluginEventSyncPeriod)
			defer ticker.Stop()
			h.sync()
			for {
				select {
				case <-ticker.C:
				case <-h.syncCh:
				}
				h.sync()
			}
		}()
	})
}

// requestSync asks the loop to re-read plugin subscriptions soon (plugin loaded or removed).
func (h *pluginEventHub) requestSync() {
	if h == nil {
		return
	}
	h.start()
	select {
	case h.syncCh <- struct{}{}:
	default:
	}
}

// pluginSubscription is what a loaded plugin wants: its patterns, handler and scope.
type pluginSubscription struct {
	patterns []string
	handler  string
	scope    string
	legacy   bool
}

func (p pluginSubscription) key() string {
	return p.handler + "|" + p.scope + "|" + strings.Join(p.patterns, ",")
}

func subscriptionFor(pluginID string) (pluginSubscription, bool) {
	if c := pluginService.EventsFor(pluginID); c != nil {
		scope := c.Scope
		if scope == "" {
			scope = pluginService.EventScopeSystem
			if pluginRequiresProjectActivation(pluginID) {
				scope = pluginService.EventScopeProject
			}
		}
		pats := append([]string{}, c.Subscribe...)
		sort.Strings(pats)
		return pluginSubscription{patterns: pats, handler: c.Handler, scope: scope}, true
	}
	if pluginService.HasCapability(pluginID, pluginService.CapEventSink) {
		return pluginSubscription{
			patterns: append([]string{}, legacySinkPatterns...),
			handler:  legacyEventSinkHandler,
			scope:    pluginService.EventScopeProject,
			legacy:   true,
		}, true
	}
	return pluginSubscription{}, false
}

// sync subscribes every loaded event plugin and drops plugins that are gone.
func (h *pluginEventHub) sync() {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[events] sync panic: %v", rec)
		}
	}()
	want := map[string]pluginSubscription{}
	for _, id := range h.s.GetHashiCorpPluginIDs() {
		if sub, ok := subscriptionFor(id); ok {
			want[id] = sub
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, cur := range h.subs {
		if w, ok := want[id]; !ok || w.key() != cur.key {
			_ = cur.unsub()
			delete(h.subs, id)
		}
	}
	for id, w := range want {
		if _, ok := h.subs[id]; ok {
			continue
		}
		pluginID, sub := id, w
		unsub, err := h.bus.Subscribe(context.Background(), events.Subscription{
			Name:     pluginID,
			Patterns: sub.patterns,
			Policy:   events.DefaultRetryPolicy(),
			Handler: func(ctx context.Context, d *events.Delivery) error {
				return h.handle(ctx, pluginID, sub, d)
			},
			OnDead: func(ctx context.Context, d *events.Delivery, err error) {
				h.recordFailure(ctx, pluginID, d, err)
			},
		})
		if err != nil {
			log.Printf("[events] subscribe %s: %v", pluginID, err)
			continue
		}
		h.subs[pluginID] = &pluginEventSub{key: sub.key(), unsub: unsub}
	}
}

// wants reports whether any installed plugin would receive this event, so the engine does not
// write events nobody listens to into the durable stream.
func (h *pluginEventHub) wants(ctx context.Context, e *events.Event) bool {
	if h == nil || e == nil {
		return false
	}
	info, known := events.LookupType(e.Type)
	ids := append(pluginService.EventPluginIDs(), pluginService.PluginIDsWithCapability(pluginService.CapEventSink)...)
	for _, id := range ids {
		sub, ok := subscriptionFor(id)
		if !ok || !events.MatchAny(sub.patterns, e.Type) {
			continue
		}
		if sub.scope == pluginService.EventScopeSystem {
			return true
		}
		if known && info.Scope == events.ScopeSystem {
			if h.s.pluginActivatedAnywhere(ctx, id) {
				return true
			}
			continue
		}
		if e.ProjectID != "" && h.s.pluginActivatedForProject(ctx, e.ProjectID, id) {
			return true
		}
	}
	return false
}

// handle delivers one event to one plugin. A nil return finishes the delivery.
func (h *pluginEventHub) handle(ctx context.Context, pluginID string, sub pluginSubscription, d *events.Delivery) error {
	e := d.Event
	if e == nil {
		return nil
	}
	if e.Type == events.TestPing {
		return nil // test events are sent straight to one plugin, never through the bus
	}
	if !h.eligible(ctx, pluginID, sub, e) {
		return nil
	}
	err := h.execute(ctx, pluginID, sub, e, d.Attempt)
	rec := PluginEventDelivery{
		EventID: e.ID, Type: e.Type, ProjectID: e.ProjectID,
		At: time.Now().UTC().Format(time.RFC3339), Attempt: d.Attempt, Result: deliveryDelivered,
		TenantID: e.TenantID, Data: e.Data,
	}
	if err != nil {
		rec.Error = err.Error()
		rec.Result = deliveryRetrying
		policy := events.DefaultRetryPolicy()
		if d.Attempt >= policy.MaxDeliver {
			rec.Result = deliveryFailed
		} else {
			rec.NextAt = time.Now().Add(policy.Wait(d.Attempt)).UTC().Format(time.RFC3339)
		}
	}
	h.noteDelivery(pluginID, rec)
	return err
}

func (h *pluginEventHub) eligible(ctx context.Context, pluginID string, sub pluginSubscription, e *events.Event) bool {
	if sub.scope == pluginService.EventScopeSystem {
		return true
	}
	if info, ok := events.LookupType(e.Type); ok && info.Scope == events.ScopeSystem {
		// A system event belongs to no project: a project-scoped plugin gets the ones it
		// subscribed to while it is activated somewhere, and none while it is activated nowhere.
		return h.s.pluginActivatedAnywhere(ctx, pluginID)
	}
	return e.ProjectID != "" && h.s.pluginActivatedForProject(ctx, e.ProjectID, pluginID)
}

// execute calls the plugin's handler function. Errors mean "try again later".
func (h *pluginEventHub) execute(ctx context.Context, pluginID string, sub pluginSubscription, e *events.Event, attempt int) error {
	plugin := h.s.tryGetPluginNoBlock(pluginID)
	if plugin == nil || plugin.Client == nil || plugin.PluginConfigurations == nil {
		return fmt.Errorf("plugin %s is not running", pluginID)
	}
	rpcClient, err := plugin.Client.Client()
	if err != nil {
		return fmt.Errorf("plugin %s: %w", pluginID, err)
	}
	raw, err := rpcClient.Dispense(plugin.PluginConfigurations.ExportedVariable)
	if err != nil {
		return fmt.Errorf("plugin %s: %w", pluginID, err)
	}
	loaded, ok := raw.(*pluginService.HashiCorpNormalPluginGRPC)
	if !ok {
		return fmt.Errorf("plugin %s is not a valid plugin", pluginID)
	}
	cctx, cancel := context.WithTimeout(ctx, pluginEventTimeout)
	defer cancel()
	contextData := h.s.pluginExecuteContext(cctx, pluginID, e.ProjectID)
	for _, args := range pluginEventArgs(sub, e, attempt) {
		resp, err := loaded.Execute(cctx, sub.handler, "function", args, contextData)
		if err != nil {
			return err
		}
		if resp != nil && !resp.Success {
			msg := strings.TrimSpace(resp.Message)
			if msg == "" {
				msg = "plugin reported a failure"
			}
			return errors.New(msg)
		}
	}
	return nil
}

// pluginEventArgs builds the handler arguments. New plugins get {"event": envelope, "attempt": n}
// (n counts from 1); plugins on the older system.events contract get their old event names and payloads.
func pluginEventArgs(sub pluginSubscription, e *events.Event, attempt int) []map[string]interface{} {
	if !sub.legacy {
		if attempt < 1 {
			attempt = 1
		}
		return []map[string]interface{}{{"event": e.ToMap(), "attempt": attempt}}
	}
	data := e.Data
	if data == nil {
		data = map[string]interface{}{}
	}
	switch {
	case strings.HasPrefix(e.Type, "document."):
		payload := map[string]interface{}{
			"model":        data["model"],
			"change_event": data["change"],
			"id":           data["id"],
			"document":     data["document"],
		}
		out := []map[string]interface{}{{"event": "publish", "payload": payload}}
		if model, _ := data["model"].(string); isOrderModelName(model) {
			out = append(out, map[string]interface{}{"event": "order", "payload": payload})
		}
		return out
	case e.Type == events.UserSignedUp:
		return []map[string]interface{}{{"event": "signup", "payload": data}}
	case e.Type == events.ErrorRaised:
		return []map[string]interface{}{{"event": "error", "payload": data}}
	}
	return nil
}

func (h *pluginEventHub) noteDelivery(pluginID string, rec PluginEventDelivery) {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := append([]PluginEventDelivery{rec}, h.recent[pluginID]...)
	if len(list) > pluginEventRecentMax {
		list = list[:pluginEventRecentMax]
	}
	h.recent[pluginID] = list
}

func (h *pluginEventHub) recentFor(pluginID, projectID string) []PluginEventDelivery {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []PluginEventDelivery{}
	for _, r := range h.recent[pluginID] {
		if projectID == "" || r.ProjectID == projectID {
			out = append(out, r)
		}
	}
	return out
}

// ---- failed deliveries (kept in the KV store so they survive restarts) ----

func (h *pluginEventHub) recordFailure(ctx context.Context, pluginID string, d *events.Delivery, err error) {
	if d == nil || d.Event == nil {
		return
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	log.Printf("[events] %s gave up on %s %s after %d tries: %s", pluginID, d.Event.Type, d.Event.ID, d.Attempt, msg)
	h.failedMu.Lock()
	defer h.failedMu.Unlock()
	list := h.loadFailed(ctx, pluginID)
	kept := []PluginEventFailure{{Event: d.Event, Attempts: d.Attempt, Error: msg, FailedAt: time.Now().UTC().Format(time.RFC3339)}}
	for _, f := range list {
		if f.Event != nil && f.Event.ID != d.Event.ID {
			kept = append(kept, f)
		}
	}
	if len(kept) > pluginEventFailedMax {
		kept = kept[:pluginEventFailedMax]
	}
	h.saveFailed(ctx, pluginID, kept)
}

func (h *pluginEventHub) loadFailed(ctx context.Context, pluginID string) []PluginEventFailure {
	if h.s.KVService == nil {
		return append([]PluginEventFailure{}, h.failedMem[pluginID]...)
	}
	raw, err := h.s.KVService.GetValue(ctx, pluginEventKVKeyPrefix+pluginID)
	if err != nil || strings.TrimSpace(raw) == "" {
		return []PluginEventFailure{}
	}
	var out []PluginEventFailure
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		log.Printf("[events] failed deliveries for %s are unreadable: %v", pluginID, err)
		return []PluginEventFailure{}
	}
	return out
}

func (h *pluginEventHub) saveFailed(ctx context.Context, pluginID string, list []PluginEventFailure) {
	if h.s.KVService == nil {
		h.failedMem[pluginID] = list
		return
	}
	if len(list) == 0 {
		_ = h.s.KVService.DelValue(ctx, pluginEventKVKeyPrefix+pluginID)
		return
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return
	}
	if err := h.s.KVService.SetValue(ctx, pluginEventKVKeyPrefix+pluginID, string(raw), 0); err != nil {
		log.Printf("[events] save failed deliveries for %s: %v", pluginID, err)
	}
}

func (h *pluginEventHub) failedFor(ctx context.Context, pluginID, projectID string) []PluginEventFailure {
	h.failedMu.Lock()
	defer h.failedMu.Unlock()
	out := []PluginEventFailure{}
	for _, f := range h.loadFailed(ctx, pluginID) {
		if f.Event != nil && (projectID == "" || f.Event.ProjectID == projectID) {
			out = append(out, f)
		}
	}
	return out
}

// takeFailed removes the named failures (all of the project's when ids is empty) and returns them.
func (h *pluginEventHub) takeFailed(ctx context.Context, pluginID, projectID string, ids []string) []PluginEventFailure {
	want := map[string]bool{}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}
	h.failedMu.Lock()
	defer h.failedMu.Unlock()
	var taken, kept []PluginEventFailure
	for _, f := range h.loadFailed(ctx, pluginID) {
		inProject := f.Event != nil && (projectID == "" || f.Event.ProjectID == projectID)
		if inProject && (len(want) == 0 || want[f.Event.ID]) {
			taken = append(taken, f)
		} else {
			kept = append(kept, f)
		}
	}
	h.saveFailed(ctx, pluginID, kept)
	return taken
}

// retry sends failed events again to this plugin only, one try each, in the background.
// A failure goes back on the failed list.
func (h *pluginEventHub) retry(ctx context.Context, pluginID, projectID string, ids []string) int {
	taken := h.takeFailed(ctx, pluginID, projectID, ids)
	if len(taken) == 0 {
		return 0
	}
	sub, ok := subscriptionFor(pluginID)
	bg := context.WithoutCancel(ctx)
	go func() {
		for _, f := range taken {
			d := &events.Delivery{Event: f.Event, Attempt: f.Attempts + 1}
			var err error
			if !ok {
				err = fmt.Errorf("plugin %s no longer listens to events", pluginID)
			} else {
				err = h.execute(bg, pluginID, sub, f.Event, d.Attempt)
			}
			rec := PluginEventDelivery{EventID: f.Event.ID, Type: f.Event.Type, ProjectID: f.Event.ProjectID,
				At: time.Now().UTC().Format(time.RFC3339), Attempt: d.Attempt, Result: deliveryDelivered,
				TenantID: f.Event.TenantID, Data: f.Event.Data}
			if err != nil {
				rec.Result, rec.Error = deliveryFailed, err.Error()
				h.recordFailure(bg, pluginID, d, err)
			}
			h.noteDelivery(pluginID, rec)
		}
	}()
	return len(taken)
}

// sendTest delivers a test.ping to one plugin right away and reports the outcome.
func (h *pluginEventHub) sendTest(ctx context.Context, pluginID, projectID, actor string) error {
	sub, ok := subscriptionFor(pluginID)
	if !ok || sub.legacy {
		return fmt.Errorf("this plugin does not listen to events")
	}
	e := events.New(events.TestPing, map[string]interface{}{"message": "Test event from the Apito console"})
	e.ProjectID, e.Actor = projectID, actor
	err := h.execute(ctx, pluginID, sub, e, 1)
	rec := PluginEventDelivery{EventID: e.ID, Type: e.Type, ProjectID: projectID,
		At: time.Now().UTC().Format(time.RFC3339), Attempt: 1, Result: deliveryDelivered, Data: e.Data}
	if err != nil {
		rec.Result, rec.Error = deliveryFailed, err.Error()
	}
	h.noteDelivery(pluginID, rec)
	return err
}

// ---- publishing ----

// PublishEvent hands an event to subscribed plugins. It never fails the caller: errors are
// logged and counted. Call it after the change is saved.
func (s *GraphQLServer) PublishEvent(ctx context.Context, e *events.Event) {
	if s == nil || s.pluginEvents == nil || e == nil || strings.TrimSpace(e.Type) == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if e.ID == "" {
		e.ID = events.NewID()
	}
	if e.Version == 0 {
		e.Version = events.EnvelopeVersion
	}
	if e.OccurredAt == "" {
		e.OccurredAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if e.Actor == "" {
		if uid, ok := ctx.Value("user_id").(string); ok {
			e.Actor = uid
		}
	}
	if e.TenantID == "" && s.Cfg != nil && s.Cfg.EventTenantHook != nil {
		e.TenantID = strings.TrimSpace(s.Cfg.EventTenantHook(ctx))
	}
	if !s.pluginEvents.wants(ctx, e) {
		return
	}
	e.Data = plainEventData(e.Data)
	if err := s.pluginEvents.bus.Publish(context.WithoutCancel(ctx), e); err != nil {
		eventPublishErrors.Add(1)
		log.Printf("[events] publish %s %s: %v", e.Type, e.ID, err)
	}
}

// PublishProjectEvent is PublishEvent for the common case: a type, a project and data.
func (s *GraphQLServer) PublishProjectEvent(ctx context.Context, eventType, projectID string, data map[string]interface{}) {
	e := events.New(eventType, data)
	e.ProjectID = projectID
	s.PublishEvent(ctx, e)
}

// plainEventData turns data into JSON-safe maps, slices and scalars (structs become maps).
func plainEventData(data map[string]interface{}) map[string]interface{} {
	if data == nil {
		return map[string]interface{}{}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return map[string]interface{}{"error": "event data could not be encoded"}
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return map[string]interface{}{}
	}
	return out
}

// pluginActivatedAnywhere reports whether pluginID is activated in at least one project.
func (s *GraphQLServer) pluginActivatedAnywhere(ctx context.Context, pluginID string) bool {
	if s != nil && s.activatedAnywhereFn != nil {
		return s.activatedAnywhereFn(ctx, pluginID)
	}
	ids, err := s.PluginActivatedProjects(ctx, pluginID)
	return err == nil && len(ids) > 0
}

// PluginActivatedForProject reports whether pluginID is activated in projectID.
func (s *GraphQLServer) PluginActivatedForProject(ctx context.Context, projectID, pluginID string) bool {
	return s.pluginActivatedForProject(ctx, projectID, pluginID)
}

// pluginActivatedForProject reports whether pluginID is switched on in projectID.
func (s *GraphQLServer) pluginActivatedForProject(ctx context.Context, projectID, pluginID string) bool {
	if s == nil || s.ProjectCache == nil || projectID == "" {
		return false
	}
	project, err := s.LoadProjectCache(ctx, projectID)
	if err != nil || project == nil {
		return false
	}
	for _, p := range project.Plugins {
		if p != nil && p.ID == pluginID && isSavedPluginActivated(p) {
			return true
		}
	}
	return false
}
