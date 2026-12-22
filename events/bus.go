package events

import (
	"context"
	"errors"
	"time"
)

// Delivery is one attempt to hand an event to a subscriber. Attempt starts at 1.
type Delivery struct {
	Event   *Event
	Attempt int
}

// Handler processes a delivery. Returning an error asks for a retry under the subscription's
// RetryPolicy; returning nil finishes the delivery (also use nil to skip an event).
type Handler func(ctx context.Context, d *Delivery) error

// DeadFunc is told about a delivery that failed on its last allowed attempt.
type DeadFunc func(ctx context.Context, d *Delivery, err error)

// RetryPolicy is how often a failed delivery is tried again.
// Backoff[i] is the wait before attempt i+2; the last value repeats when there are fewer
// entries than MaxDeliver-1.
type RetryPolicy struct {
	Backoff    []time.Duration
	MaxDeliver int
}

// DefaultRetryPolicy: 6 tries over about 9 hours (1m, 5m, 30m, 2h, 6h between them).
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		Backoff:    []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour},
		MaxDeliver: 6,
	}
}

// Normalized fills defaults so callers never see MaxDeliver < 1 or an empty backoff.
func (p RetryPolicy) Normalized() RetryPolicy {
	def := DefaultRetryPolicy()
	if p.MaxDeliver <= 0 {
		p.MaxDeliver = def.MaxDeliver
	}
	if len(p.Backoff) == 0 {
		p.Backoff = def.Backoff
	}
	return p
}

// Wait returns the delay before the next attempt after attempt failed.
func (p RetryPolicy) Wait(attempt int) time.Duration {
	p = p.Normalized()
	i := attempt - 1
	if i < 0 {
		i = 0
	}
	if i >= len(p.Backoff) {
		i = len(p.Backoff) - 1
	}
	return p.Backoff[i]
}

// Subscription is a named, durable interest in events. Name must be stable across restarts
// (the plugin id): a durable bus resumes delivery from where that name left off.
type Subscription struct {
	Name     string
	Patterns []string
	Policy   RetryPolicy
	Handler  Handler
	OnDead   DeadFunc
}

// Bus delivers published events at least once to every matching subscription.
type Bus interface {
	// Publish queues an event. It must not block on subscribers.
	Publish(ctx context.Context, e *Event) error
	// Subscribe starts delivering matching events to sub.Handler until the returned func is called.
	Subscribe(ctx context.Context, sub Subscription) (unsubscribe func() error, err error)
	// Close stops delivery and releases resources.
	Close() error
}

// Provider is implemented by a realtime transport that can also carry events durably
// (for example NATS with JetStream). The engine uses it when present, else a MemoryBus.
type Provider interface {
	EventBus() (Bus, error)
}

// ErrQueueFull is reported to OnDead when a memory subscriber cannot keep up.
var ErrQueueFull = errors.New("event queue is full")

// ErrBusClosed is returned after Close.
var ErrBusClosed = errors.New("event bus is closed")
