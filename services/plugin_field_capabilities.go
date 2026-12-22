package services

import (
	"strings"
	"sync"
)

// Plugin system GraphQL fields are unknown to the static capability bindings, so
// apt_ access tokens are refused on them. A plugin opens a field to access tokens
// by declaring a capability for it in its manifest; the resolver records those
// here when the plugin loads.

var pluginFieldCaps = struct {
	sync.RWMutex
	byField map[string]string            // system field name -> capability
	owned   map[string]map[string]string // plugin id -> its entries
}{byField: map[string]string{}, owned: map[string]map[string]string{}}

// SetPluginSystemFieldCapabilities replaces a plugin's field -> capability entries.
// Field names are the system schema keys (already prefixed). A field another
// plugin registered first is left to that plugin.
func SetPluginSystemFieldCapabilities(pluginID string, fields map[string]string) {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return
	}
	pluginFieldCaps.Lock()
	defer pluginFieldCaps.Unlock()
	clearPluginFieldCapsLocked(pluginID)
	mine := map[string]string{}
	for field, capability := range fields {
		field, capability = strings.TrimSpace(field), strings.TrimSpace(capability)
		if field == "" || capability == "" {
			continue
		}
		if _, taken := pluginFieldCaps.byField[field]; taken {
			continue
		}
		pluginFieldCaps.byField[field] = capability
		mine[field] = capability
	}
	if len(mine) > 0 {
		pluginFieldCaps.owned[pluginID] = mine
	}
}

// ClearPluginSystemFieldCapabilities removes a plugin's entries (plugin stopped).
func ClearPluginSystemFieldCapabilities(pluginID string) {
	pluginFieldCaps.Lock()
	defer pluginFieldCaps.Unlock()
	clearPluginFieldCapsLocked(strings.TrimSpace(pluginID))
}

func clearPluginFieldCapsLocked(pluginID string) {
	for field := range pluginFieldCaps.owned[pluginID] {
		delete(pluginFieldCaps.byField, field)
	}
	delete(pluginFieldCaps.owned, pluginID)
}

func pluginSystemFieldCapability(field string) (string, bool) {
	pluginFieldCaps.RLock()
	defer pluginFieldCaps.RUnlock()
	c, ok := pluginFieldCaps.byField[field]
	return c, ok
}

// Editions that add system GraphQL roots register their capability bindings
// here at boot (the Ext pattern), instead of open-core listing their names.
var extraSystemFieldCaps = struct {
	sync.RWMutex
	m map[string]string
}{m: map[string]string{}}

// RegisterSystemGraphQLCapabilities binds extra system root fields to capabilities.
// A field open-core already binds keeps its open-core binding.
func RegisterSystemGraphQLCapabilities(bindings map[string]string) {
	extraSystemFieldCaps.Lock()
	defer extraSystemFieldCaps.Unlock()
	for field, capability := range bindings {
		field, capability = strings.TrimSpace(field), strings.TrimSpace(capability)
		if field == "" || capability == "" {
			continue
		}
		extraSystemFieldCaps.m[field] = capability
	}
}

func extraSystemFieldCapability(field string) (string, bool) {
	extraSystemFieldCaps.RLock()
	defer extraSystemFieldCaps.RUnlock()
	c, ok := extraSystemFieldCaps.m[field]
	return c, ok
}
