package plugin

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/apito-io/engine/events"
)

// EventsContractVersion is the version of the events block plugins declare.
const EventsContractVersion = 1

// Event subscription scopes.
const (
	EventScopeProject = "project" // only events of projects where the plugin is activated
	EventScopeSystem  = "system"  // every matching event, including system-wide ones
)

var handlerNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// EventsContribution is a plugin's declared interest in engine events.
//
//	contributions:
//	  events:
//	    contract_version: 1
//	    handler: on_event
//	    subscribe: ["invoice.paid", "document.*"]
//	    scope: project   # or system; default follows the plugin's capabilities
type EventsContribution struct {
	ContractVersion int      `json:"contract_version" yaml:"contract_version"`
	Handler         string   `json:"handler" yaml:"handler"`
	Subscribe       []string `json:"subscribe" yaml:"subscribe"`
	Scope           string   `json:"scope,omitempty" yaml:"scope,omitempty"`
}

// ValidateEventsContribution checks the contract version, the handler name and every pattern.
func ValidateEventsContribution(c *EventsContribution) error {
	if c == nil {
		return fmt.Errorf("events contribution is nil")
	}
	if c.ContractVersion != EventsContractVersion {
		return fmt.Errorf("events contract_version %d is not supported (want %d)", c.ContractVersion, EventsContractVersion)
	}
	if !handlerNamePattern.MatchString(c.Handler) {
		return fmt.Errorf("events handler %q is invalid", c.Handler)
	}
	if len(c.Subscribe) == 0 {
		return fmt.Errorf("events subscribe needs at least one event type")
	}
	for _, p := range c.Subscribe {
		if !events.ValidPattern(p) {
			return fmt.Errorf("events subscribe %q is not an event type or family (such as invoice.paid or invoice.*)", p)
		}
	}
	if c.Scope != "" && c.Scope != EventScopeProject && c.Scope != EventScopeSystem {
		return fmt.Errorf("events scope %q must be project or system", c.Scope)
	}
	return nil
}

// NormalizeEventsContribution trims fields, lower-cases patterns and drops duplicates.
func NormalizeEventsContribution(c *EventsContribution) *EventsContribution {
	if c == nil {
		return nil
	}
	out := &EventsContribution{
		ContractVersion: c.ContractVersion,
		Handler:         strings.TrimSpace(c.Handler),
		Scope:           strings.ToLower(strings.TrimSpace(c.Scope)),
	}
	seen := map[string]struct{}{}
	for _, p := range c.Subscribe {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out.Subscribe = append(out.Subscribe, p)
	}
	return out
}

func cloneEvents(c *EventsContribution) *EventsContribution {
	if c == nil {
		return nil
	}
	out := *c
	if c.Subscribe != nil {
		out.Subscribe = append([]string{}, c.Subscribe...)
	}
	return &out
}

// EventsFor returns the validated events block of a loaded plugin, or nil.
func EventsFor(pluginID string) *EventsContribution {
	c := ContributionsFor(strings.TrimSpace(pluginID))
	if c == nil || c.Events == nil {
		return nil
	}
	return c.Events
}

// EventPluginIDs lists plugins that declared an events block.
func EventPluginIDs() []string {
	capMu.RLock()
	defer capMu.RUnlock()
	out := make([]string, 0)
	for id, c := range contribIndex {
		if c != nil && c.Events != nil {
			out = append(out, id)
		}
	}
	return out
}
