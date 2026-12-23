package resolver

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/apito-io/engine/services"
	pluginService "github.com/apito-io/engine/services/plugin"
)

// StopHashiCorpPlugin kills a loaded plugin and drops it from the cache and the installed list,
// so the monitor does not restart it. A plugin that is not loaded is left alone.
func (s *GraphQLServer) StopHashiCorpPlugin(pluginID string) error {
	pluginCache := s.TryGetPlugin(pluginID)
	if pluginCache == nil {
		return nil // Plugin is not loaded
	}

	if pluginCache.Client != nil {
		pluginCache.Client.Kill()
	}

	// Remove from cache
	s.RemoveHashiCorpPlugin(pluginID)
	services.ClearPluginSystemFieldCapabilities(pluginID)
	services.RevokePluginToken(pluginID)

	// Remove from installed plugin list
	s.RemoveInstalledHCPlugin(pluginID)

	return nil
}

// StartHashiCorpPlugin loads a plugin from the registry when it is not running, or restarts it
// through the monitor. It returns "loaded", "reloaded" or "registered_but_disabled".
func (s *GraphQLServer) StartHashiCorpPlugin(pluginID string) (string, error) {
	// Check if plugin monitor is available
	if s.PluginMonitor == nil {
		return "", fmt.Errorf("plugin monitor is not initialized")
	}

	// Check if plugin exists in cache
	plugin := s.TryGetPlugin(pluginID)

	// If plugin not found in cache, try to load it from registry
	if plugin == nil {
		fmt.Printf("🔍 [PLUGIN-V2] Plugin %s not found in cache, attempting to load from registry...\n", pluginID)

		// Load plugin registry to get configuration
		_hashiCorpPlugins, err := pluginService.LoadHashiCorpPluginRegistry(s.Cfg)
		if err != nil {
			return "", fmt.Errorf("failed to load plugin registry: %w", err)
		}

		pluginDetails, exists := _hashiCorpPlugins[pluginID]
		if !exists {
			return "", fmt.Errorf("plugin %s not found in registry", pluginID)
		}

		// Check if plugin is enabled before loading
		if !pluginDetails.Enable {
			return "registered_but_disabled", nil
		}

		// Attempt to load the plugin
		pluginDir := filepath.Join(s.Cfg.PluginPath, pluginID)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		fmt.Printf("🚀 [PLUGIN-V2] Loading plugin %s from directory: %s\n", pluginID, pluginDir)

		_, err = s.LoadHashiCorpPlugin(ctx, pluginDir, pluginDetails)
		if err != nil {
			return "", fmt.Errorf("failed to load plugin %s: %w", pluginID, err)
		}

		// Register plugin with monitor for health tracking
		if s.PluginMonitor != nil {
			s.PluginMonitor.RegisterPlugin(pluginID)
		}

		fmt.Printf("✅ [PLUGIN-V2] Successfully loaded plugin %s (version: %s)\n",
			pluginID, pluginDetails.Version)

		return "loaded", nil
	}

	// Plugin exists in cache, check if it's enabled
	if !plugin.PluginConfigurations.Enable {
		return "registered_but_disabled", nil
	}

	// Use plugin monitor's restart function for efficient restart
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	fmt.Printf("🔄 [PLUGIN-V2] Initiating hot reload for plugin: %s\n", pluginID)

	err := s.PluginMonitor.RestartPlugin(ctx, pluginID)
	if err != nil {
		return "", fmt.Errorf("failed to restart plugin via monitor: %w", err)
	}

	// Verify the plugin was successfully reloaded
	reloadedPlugin := s.TryGetPlugin(pluginID)
	if reloadedPlugin == nil {
		return "", fmt.Errorf("plugin %s was not found after restart", pluginID)
	}

	fmt.Printf("🔄 [PLUGIN-V2] Successfully hot reloaded plugin %s (version: %s)\n",
		pluginID, reloadedPlugin.PluginConfigurations.Version)

	return "reloaded", nil
}

// PausePlugin stops a running plugin for maintenance (for example while its data file is
// restored) and returns a function that starts it again. A plugin that is not running is
// left stopped and resume does nothing.
func (s *GraphQLServer) PausePlugin(pluginID string) (resume func() error, err error) {
	if s.TryGetPlugin(pluginID) == nil {
		return func() error { return nil }, nil
	}
	if err := s.StopHashiCorpPlugin(pluginID); err != nil {
		return nil, err
	}
	return func() error {
		_, err := s.StartHashiCorpPlugin(pluginID)
		return err
	}, nil
}
