package events

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRegisterTypeRejectsBadNames(t *testing.T) {
	for _, bad := range []string{"", "invoice", "Invoice.Paid", "invoice..paid", "invoice.paid.", "1nvoice.paid"} {
		if err := RegisterType(bad, ScopeProject, ""); err == nil {
			t.Fatalf("%q should be refused", bad)
		}
	}
	if err := RegisterType("unit_test.thing_done", "galaxy", ""); err == nil {
		t.Fatal("unknown scope should be refused")
	}
	if err := RegisterType("unit_test.thing_done", ScopeSystem, " Something happened. "); err != nil {
		t.Fatal(err)
	}
	got, ok := LookupType("unit_test.thing_done")
	if !ok || got.Scope != ScopeSystem || got.Description != "Something happened." {
		t.Fatalf("%+v %v", got, ok)
	}
}

func TestPatterns(t *testing.T) {
	for _, p := range []string{"*", "invoice.*", "invoice.paid", "document.*", "a.b.*"} {
		if !ValidPattern(p) {
			t.Fatalf("%q should be valid", p)
		}
	}
	for _, p := range []string{"", "invoice", "*.paid", "invoice.**", "Invoice.*", "invoice paid"} {
		if ValidPattern(p) {
			t.Fatalf("%q should be invalid", p)
		}
	}
	cases := []struct {
		p, typ string
		want   bool
	}{
		{"*", "invoice.paid", true},
		{"invoice.*", "invoice.paid", true},
		{"invoice.*", "invoices.paid", false},
		{"invoice.paid", "invoice.paid", true},
		{"invoice.paid", "invoice.paid_late", false},
		{"document.*", "document.created", true},
	}
	for _, c := range cases {
		if got := Match(c.p, c.typ); got != c.want {
			t.Fatalf("Match(%q,%q)=%v", c.p, c.typ, got)
		}
	}
}

func TestOSSCatalogRegistered(t *testing.T) {
	for _, name := range []string{DocumentCreated, UserSignedUp, ErrorRaised, PaymentSucceeded, PluginStatusChanged, TestPing} {
		if _, ok := LookupType(name); !ok {
			t.Fatalf("%s not registered", name)
		}
	}
}

func TestEnvelope(t *testing.T) {
	a, b := New(DocumentCreated, map[string]interface{}{"x": 1}), New(DocumentCreated, nil)
	if a.ID == "" || a.ID == b.ID || a.ID > b.ID {
		t.Fatalf("ids must be unique and sortable: %s %s", a.ID, b.ID)
	}
	if a.Version != EnvelopeVersion || a.OccurredAt == "" {
		t.Fatalf("%+v", a)
	}
	c := a.Clone()
	c.Data["x"] = 2
	if a.Data["x"] != 1 {
		t.Fatal("clone shares data")
	}
	if m := b.ToMap(); m["data"] == nil || m["project_id"] != nil {
		t.Fatalf("%v", m)
	}
}

func fastPolicy(max int) RetryPolicy {
	return RetryPolicy{Backoff: []time.Duration{5 * time.Millisecond}, MaxDeliver: max}
}

func TestMemoryBusDeliversOnlyMatching(t *testing.T) {
	b := NewMemoryBus()
	defer b.Close()
	got := make(chan string, 10)
	_, err := b.Subscribe(context.Background(), Subscription{
		Name: "p1", Patterns: []string{"invoice.*"}, Policy: fastPolicy(3),
		Handler: func(_ context.Context, d *Delivery) error { got <- d.Event.Type; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = b.Publish(context.Background(), New("document.created", nil))
	_ = b.Publish(context.Background(), New("invoice.paid", nil))
	select {
	case typ := <-got:
		if typ != "invoice.paid" {
			t.Fatalf("got %s", typ)
		}
	case <-time.After(time.Second):
		t.Fatal("not delivered")
	}
	select {
	case typ := <-got:
		t.Fatalf("unexpected %s", typ)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestMemoryBusRetriesThenDeadLetters(t *testing.T) {
	b := NewMemoryBus()
	defer b.Close()
	var calls int32
	dead := make(chan *Delivery, 1)
	_, err := b.Subscribe(context.Background(), Subscription{
		Name: "p1", Patterns: []string{"*"}, Policy: fastPolicy(3),
		Handler: func(context.Context, *Delivery) error { atomic.AddInt32(&calls, 1); return errors.New("down") },
		OnDead:  func(_ context.Context, d *Delivery, err error) { dead <- d },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = b.Publish(context.Background(), New("invoice.paid", nil))
	select {
	case d := <-dead:
		if d.Attempt != 3 || atomic.LoadInt32(&calls) != 3 {
			t.Fatalf("attempt %d calls %d", d.Attempt, calls)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("never dead-lettered")
	}
}

func TestMemoryBusRecoversAfterFailures(t *testing.T) {
	b := NewMemoryBus()
	defer b.Close()
	var mu sync.Mutex
	attempts := []int{}
	done := make(chan struct{})
	_, _ = b.Subscribe(context.Background(), Subscription{
		Name: "p1", Patterns: []string{"*"}, Policy: fastPolicy(5),
		Handler: func(_ context.Context, d *Delivery) error {
			mu.Lock()
			attempts = append(attempts, d.Attempt)
			mu.Unlock()
			if d.Attempt < 3 {
				return errors.New("not yet")
			}
			close(done)
			return nil
		},
		OnDead: func(context.Context, *Delivery, error) { t.Error("should not dead-letter") },
	})
	_ = b.Publish(context.Background(), New("invoice.paid", nil))
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("never succeeded")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(attempts) != 3 || attempts[2] != 3 {
		t.Fatalf("%v", attempts)
	}
}

func TestMemoryBusPanicIsAnError(t *testing.T) {
	b := NewMemoryBus()
	defer b.Close()
	dead := make(chan error, 1)
	_, _ = b.Subscribe(context.Background(), Subscription{
		Name: "p1", Patterns: []string{"*"}, Policy: fastPolicy(1),
		Handler: func(context.Context, *Delivery) error { panic("boom") },
		OnDead:  func(_ context.Context, _ *Delivery, err error) { dead <- err },
	})
	_ = b.Publish(context.Background(), New("invoice.paid", nil))
	select {
	case err := <-dead:
		if err == nil {
			t.Fatal("want error")
		}
	case <-time.After(time.Second):
		t.Fatal("panic not reported")
	}
}

func TestMemoryBusUnsubscribeAndClose(t *testing.T) {
	b := NewMemoryBus()
	var calls int32
	unsub, _ := b.Subscribe(context.Background(), Subscription{
		Name: "p1", Patterns: []string{"*"},
		Handler: func(context.Context, *Delivery) error { atomic.AddInt32(&calls, 1); return nil },
	})
	_ = unsub()
	_ = b.Publish(context.Background(), New("invoice.paid", nil))
	time.Sleep(30 * time.Millisecond)
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatal("delivered after unsubscribe")
	}
	_ = b.Close()
	if err := b.Publish(context.Background(), New("invoice.paid", nil)); !errors.Is(err, ErrBusClosed) {
		t.Fatalf("want ErrBusClosed, got %v", err)
	}
}

func TestRetryPolicyWait(t *testing.T) {
	p := DefaultRetryPolicy()
	if p.Wait(1) != time.Minute || p.Wait(5) != 6*time.Hour || p.Wait(9) != 6*time.Hour {
		t.Fatal("wait table wrong")
	}
	if (RetryPolicy{}).Normalized().MaxDeliver != 6 {
		t.Fatal("default max deliver")
	}
}
