// Package events is the engine's event contract: typed events the engine publishes after a
// change is saved, and the bus that delivers them at least once to subscribers (plugins).
//
// The engine publishes; subscribers only ever see the Event envelope. Event types are plain
// strings registered at boot, so a host binary can add its own types without this package
// knowing about them.
package events

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"
)

// EnvelopeVersion is the version of the Event envelope plugins receive.
const EnvelopeVersion = 1

// Event is what the engine publishes and what a subscriber receives.
type Event struct {
	ID             string                 `json:"id"`
	Type           string                 `json:"type"`
	Version        int                    `json:"version"`
	OccurredAt     string                 `json:"occurred_at"`
	OrganizationID string                 `json:"organization_id,omitempty"`
	ProjectID      string                 `json:"project_id,omitempty"`
	TenantID       string                 `json:"tenant_id,omitempty"`
	Actor          string                 `json:"actor,omitempty"`
	IdempotencyKey string                 `json:"idempotency_key,omitempty"`
	Data           map[string]interface{} `json:"data,omitempty"`
}

// Scope says which subscribers may receive a type.
//   - ScopeProject: tied to one project; a project plugin receives it only where it is activated.
//   - ScopeSystem: engine-wide; only system plugins receive it.
type Scope string

const (
	ScopeProject Scope = "project"
	ScopeSystem  Scope = "system"
)

// TypeInfo describes a registered event type.
type TypeInfo struct {
	Name        string `json:"name"`
	Scope       Scope  `json:"scope"`
	Description string `json:"description"`
}

var (
	typeNamePattern    = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	patternPrefixShape = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)

	typesMu sync.RWMutex
	types   = map[string]TypeInfo{}

	entropyMu sync.Mutex
	entropy   = ulid.Monotonic(rand.Reader, 0)
)

// RegisterType adds an event type. Registering the same name again replaces its description.
// Names are lower-case dotted words, at least two parts: "invoice.paid", "document.created".
func RegisterType(name string, scope Scope, description string) error {
	name = strings.TrimSpace(name)
	if !typeNamePattern.MatchString(name) {
		return fmt.Errorf("event type %q must be lower-case dotted words such as invoice.paid", name)
	}
	if scope != ScopeProject && scope != ScopeSystem {
		return fmt.Errorf("event type %q: scope must be project or system", name)
	}
	typesMu.Lock()
	types[name] = TypeInfo{Name: name, Scope: scope, Description: strings.TrimSpace(description)}
	typesMu.Unlock()
	return nil
}

// MustRegisterType is RegisterType for boot-time tables; it panics on a malformed name.
func MustRegisterType(name string, scope Scope, description string) {
	if err := RegisterType(name, scope, description); err != nil {
		panic(err)
	}
}

// LookupType returns a registered type.
func LookupType(name string) (TypeInfo, bool) {
	typesMu.RLock()
	defer typesMu.RUnlock()
	t, ok := types[strings.TrimSpace(name)]
	return t, ok
}

// Types returns every registered type, sorted by name.
func Types() []TypeInfo {
	typesMu.RLock()
	out := make([]TypeInfo, 0, len(types))
	for _, t := range types {
		out = append(out, t)
	}
	typesMu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ValidPattern reports whether p is a usable subscription pattern:
// "*" (everything), "prefix.*" (a family such as "invoice.*"), or an exact dotted name.
// Exact names need not be registered yet: a plugin may load before the host registers its types.
func ValidPattern(p string) bool {
	p = strings.TrimSpace(p)
	if p == "*" {
		return true
	}
	if strings.HasSuffix(p, ".*") {
		return patternPrefixShape.MatchString(strings.TrimSuffix(p, ".*"))
	}
	return typeNamePattern.MatchString(p)
}

// Match reports whether eventType matches pattern (see ValidPattern).
func Match(pattern, eventType string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" || eventType == "" {
		return false
	}
	if pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, ".*") {
		return strings.HasPrefix(eventType, strings.TrimSuffix(pattern, "*"))
	}
	return pattern == eventType
}

// MatchAny reports whether eventType matches any of patterns.
func MatchAny(patterns []string, eventType string) bool {
	for _, p := range patterns {
		if Match(p, eventType) {
			return true
		}
	}
	return false
}

// NewID returns a new sortable event id (ULID).
func NewID() string {
	entropyMu.Lock()
	defer entropyMu.Unlock()
	return ulid.MustNew(ulid.Timestamp(time.Now()), entropy).String()
}

// New builds an event with an id, the envelope version and the current time.
func New(eventType string, data map[string]interface{}) *Event {
	return &Event{
		ID:         NewID(),
		Type:       eventType,
		Version:    EnvelopeVersion,
		OccurredAt: time.Now().UTC().Format(time.RFC3339Nano),
		Data:       data,
	}
}

// Clone returns a copy whose Data map can be changed without touching the original.
func (e *Event) Clone() *Event {
	if e == nil {
		return nil
	}
	out := *e
	if e.Data != nil {
		out.Data = make(map[string]interface{}, len(e.Data))
		for k, v := range e.Data {
			out.Data[k] = v
		}
	}
	return &out
}

// ToMap renders the envelope as a plain map (for plugin arguments and JSON views).
func (e *Event) ToMap() map[string]interface{} {
	if e == nil {
		return nil
	}
	m := map[string]interface{}{
		"id":          e.ID,
		"type":        e.Type,
		"version":     e.Version,
		"occurred_at": e.OccurredAt,
	}
	put := func(k, v string) {
		if v != "" {
			m[k] = v
		}
	}
	put("organization_id", e.OrganizationID)
	put("project_id", e.ProjectID)
	put("tenant_id", e.TenantID)
	put("actor", e.Actor)
	put("idempotency_key", e.IdempotencyKey)
	if e.Data != nil {
		m["data"] = e.Data
	} else {
		m["data"] = map[string]interface{}{}
	}
	return m
}
