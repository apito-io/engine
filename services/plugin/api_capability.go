package plugin

import (
	"fmt"
	"strings"

	"github.com/apito-io/engine/authz"
)

// ValidateAPICapabilities checks the capability declared on each API operation:
// it must be a known access-token capability, and a public REST route can't
// require one (public routes have no caller to check).
func ValidateAPICapabilities(api *APIContribution) error {
	if api == nil {
		return nil
	}
	check := func(where, capability string) error {
		capability = strings.TrimSpace(capability)
		if capability == "" {
			return nil
		}
		if _, ok := authz.Get(capability); !ok {
			return fmt.Errorf("plugin contributions: %s: unknown capability %q", where, capability)
		}
		return nil
	}
	for _, op := range api.REST {
		where := fmt.Sprintf("rest %s %s", strings.ToUpper(op.Method), op.Path)
		if err := check(where, op.Capability); err != nil {
			return err
		}
		if strings.TrimSpace(op.Capability) != "" && normalizeRESTAccess(op.Access) == "public" {
			return fmt.Errorf("plugin contributions: %s: a public route can't require capability %q", where, op.Capability)
		}
	}
	for _, op := range api.Queries {
		if err := check("query "+op.Name, op.Capability); err != nil {
			return err
		}
	}
	for _, op := range api.Mutations {
		if err := check("mutation "+op.Name, op.Capability); err != nil {
			return err
		}
	}
	return nil
}

// RESTCapability returns the capability the manifest declares for a route, "" if none.
func RESTCapability(pluginID, method, path string) string {
	c := ContributionsFor(pluginID)
	if c == nil || c.API == nil {
		return ""
	}
	for _, op := range c.API.REST {
		if strings.EqualFold(op.Method, method) && op.Path == path {
			return op.Capability
		}
	}
	return ""
}

// GraphQLCapabilities returns field name -> declared capability for a plugin's
// queries and mutations that declare one.
func GraphQLCapabilities(pluginID string) map[string]string {
	c := ContributionsFor(pluginID)
	if c == nil || c.API == nil {
		return nil
	}
	out := map[string]string{}
	for _, ops := range [][]APIOperation{c.API.Queries, c.API.Mutations} {
		for _, op := range ops {
			if op.Capability != "" {
				out[op.Name] = op.Capability
			}
		}
	}
	return out
}
