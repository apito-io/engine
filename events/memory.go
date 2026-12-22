package events

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// MemoryBus delivers events inside the process. Retries are kept in memory, so events still
// waiting for a retry are lost on restart. Hosts with JetStream use a durable bus instead.
type MemoryBus struct {
	mu      sync.RWMutex
	subs    map[string]*memorySub
	closed  bool
	workers int
	queue   int
}

type memorySub struct {
	sub    Subscription
	jobs   chan *Delivery
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewMemoryBus returns an in-process bus: 4 workers and a 4096-event queue per subscription.
func NewMemoryBus() *MemoryBus {
	return &MemoryBus{subs: map[string]*memorySub{}, workers: 4, queue: 4096}
}

// Publish fans the event out to every matching subscription without waiting for handlers.
func (b *MemoryBus) Publish(ctx context.Context, e *Event) error {
	if e == nil || strings.TrimSpace(e.Type) == "" {
		return fmt.Errorf("event type is required")
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return ErrBusClosed
	}
	for _, s := range b.subs {
		if !MatchAny(s.sub.Patterns, e.Type) {
			continue
		}
		d := &Delivery{Event: e.Clone(), Attempt: 1}
		select {
		case s.jobs <- d:
		default:
			log.Printf("[events] %s: queue full, %s %s not delivered", s.sub.Name, e.Type, e.ID)
			if s.sub.OnDead != nil {
				go s.sub.OnDead(context.WithoutCancel(ctx), d, ErrQueueFull)
			}
		}
	}
	return nil
}

// Subscribe starts workers for sub. A second Subscribe with the same name replaces the first.
func (b *MemoryBus) Subscribe(ctx context.Context, sub Subscription) (func() error, error) {
	sub.Name = strings.TrimSpace(sub.Name)
	if sub.Name == "" || sub.Handler == nil {
		return nil, fmt.Errorf("subscription name and handler are required")
	}
	if len(sub.Patterns) == 0 {
		return nil, fmt.Errorf("subscription %s has no event patterns", sub.Name)
	}
	sub.Policy = sub.Policy.Normalized()
	if ctx == nil {
		ctx = context.Background()
	}
	sctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &memorySub{sub: sub, jobs: make(chan *Delivery, b.queue), ctx: sctx, cancel: cancel}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		cancel()
		return nil, ErrBusClosed
	}
	prev := b.subs[sub.Name]
	b.subs[sub.Name] = s
	b.mu.Unlock()
	if prev != nil {
		prev.stop()
	}

	for i := 0; i < b.workers; i++ {
		s.wg.Add(1)
		go s.run()
	}
	return func() error {
		b.mu.Lock()
		if b.subs[sub.Name] == s {
			delete(b.subs, sub.Name)
		}
		b.mu.Unlock()
		s.stop()
		return nil
	}, nil
}

// Close stops every subscription.
func (b *MemoryBus) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	subs := b.subs
	b.subs = map[string]*memorySub{}
	b.mu.Unlock()
	for _, s := range subs {
		s.stop()
	}
	return nil
}

func (s *memorySub) stop() {
	s.cancel()
	s.wg.Wait()
}

func (s *memorySub) run() {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case d := <-s.jobs:
			s.deliver(d)
		}
	}
}

func (s *memorySub) deliver(d *Delivery) {
	err := safeHandle(s.ctx, s.sub.Handler, d)
	if err == nil {
		return
	}
	if d.Attempt >= s.sub.Policy.MaxDeliver {
		if s.sub.OnDead != nil {
			s.sub.OnDead(s.ctx, d, err)
		}
		return
	}
	next := &Delivery{Event: d.Event, Attempt: d.Attempt + 1}
	wait := s.sub.Policy.Wait(d.Attempt)
	timer := time.NewTimer(wait)
	go func() {
		defer timer.Stop()
		select {
		case <-s.ctx.Done():
		case <-timer.C:
			select {
			case s.jobs <- next:
			case <-s.ctx.Done():
			}
		}
	}()
}

// safeHandle runs a handler and turns a panic into an error so one bad event cannot stop a worker.
func safeHandle(ctx context.Context, h Handler, d *Delivery) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("handler panic: %v", rec)
		}
	}()
	return h(ctx, d)
}

var _ Bus = (*MemoryBus)(nil)
