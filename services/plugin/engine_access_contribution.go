package plugin

import (
	"fmt"
	"sort"
	"strings"

	"github.com/apito-io/engine/authz"
)

// EngineAccessContribution asks for a token the plugin uses to call the engine's system API.
// The host mints it at launch with exactly these capabilities, passes it in the plugin's
// environment, and never shows it. Danger capabilities (deleting data, publishing schema,
// deploying plugins, ...) can't be requested.
//
//	contributions:
//	  engine_access:
//	    capabilities: [tenants.read, tenants.write]
//	    scope: system   # every project; project = only where the plugin is activated
type EngineAccessContribution struct {
	Capabilities []string `json:"capabilities" yaml:"capabilities"`
	Scope        string   `json:"scope,omitempty" yaml:"scope,omitempty"`
}

// ValidateEngineAccess checks every capability is known and not a danger capability.
func ValidateEngineAccess(c *EngineAccessContribution) error {
	if c == nil {
		return fmt.Errorf("engine_access contribution is nil")
	}
	if len(c.Capabilities) == 0 {
		return fmt.Errorf("engine_access needs at least one capability")
	}
	caps, err := authz.ValidateCapabilities(c.Capabilities)
	if err != nil {
		return fmt.Errorf("engine_access: %w", err)
	}
	for _, id := range caps {
		if authz.HasDangerCapability([]string{id}) {
			return fmt.Errorf("engine_access can't ask for %s", id)
		}
	}
	if c.Scope != "" && c.Scope != EventScopeSystem && c.Scope != EventScopeProject {
		return fmt.Errorf("engine_access scope %q must be system or project", c.Scope)
	}
	return nil
}

// NormalizeEngineAccess trims, de-duplicates and sorts capabilities.
func NormalizeEngineAccess(c *EngineAccessContribution) *EngineAccessContribution {
	if c == nil {
		return nil
	}
	seen := map[string]struct{}{}
	out := &EngineAccessContribution{Scope: strings.ToLower(strings.TrimSpace(c.Scope))}
	for _, id := range c.Capabilities {
		id = strings.ToLower(strings.TrimSpace(id))
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out.Capabilities = append(out.Capabilities, id)
	}
	sort.Strings(out.Capabilities)
	return out
}

func cloneEngineAccess(c *EngineAccessContribution) *EngineAccessContribution {
	if c == nil {
		return nil
	}
	return &EngineAccessContribution{Capabilities: append([]string{}, c.Capabilities...), Scope: c.Scope}
}

// EngineAccessFor returns a plugin's requested capabilities, or nil.
func EngineAccessFor(pluginID string) []string {
	c := ContributionsFor(strings.TrimSpace(pluginID))
	if c == nil || c.EngineAccess == nil {
		return nil
	}
	return append([]string{}, c.EngineAccess.Capabilities...)
}

// EngineAccessScope is the declared scope of a plugin's engine access ("" when not declared).
func EngineAccessScope(pluginID string) string {
	c := ContributionsFor(strings.TrimSpace(pluginID))
	if c == nil || c.EngineAccess == nil {
		return ""
	}
	return c.EngineAccess.Scope
}
