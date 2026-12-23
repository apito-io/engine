package resolver

import (
	"context"
	"log"
	"strings"

	"github.com/apito-io/engine/services"
	pluginService "github.com/apito-io/engine/services/plugin"
)

// Environment a plugin with contributions.engine_access gets at launch.
const (
	PluginEngineURLEnv   = "APITO_ENGINE_URL"
	PluginEngineTokenEnv = "APITO_ENGINE_TOKEN"
)

// pluginEngineAccessEnv mints the plugin's engine token (replacing the previous one) and
// returns the environment entries for it. Plugins without engine_access get nothing.
func (s *GraphQLServer) pluginEngineAccessEnv(pluginID string) []string {
	caps := pluginService.EngineAccessFor(pluginID)
	if len(caps) == 0 {
		services.RevokePluginToken(pluginID)
		return nil
	}
	s.installPluginProjectAuthorizer()
	token, err := services.MintPluginToken(pluginID, caps)
	if err != nil {
		log.Printf("[plugins] %s: no engine access token: %v", pluginID, err)
		return nil
	}
	return []string{PluginEngineURLEnv + "=" + s.pluginEngineURL(), PluginEngineTokenEnv + "=" + token}
}

// pluginEngineURL is the engine's own address as seen from a plugin on the same host.
func (s *GraphQLServer) pluginEngineURL() string {
	port := "5050"
	if s != nil && s.Cfg != nil && strings.TrimSpace(s.Cfg.ServePort) != "" {
		port = strings.TrimSpace(s.Cfg.ServePort)
	}
	return "http://127.0.0.1:" + port
}

// installPluginProjectAuthorizer sets the project rule for plugin tokens: engine_access with
// scope system may act in every project; scope project (or no scope on a plugin that needs
// project activation) only where the plugin is activated.
func (s *GraphQLServer) installPluginProjectAuthorizer() {
	services.SetPluginProjectAuthorizer(func(ctx context.Context, pluginID, projectID string) bool {
		switch pluginService.EngineAccessScope(pluginID) {
		case pluginService.EventScopeSystem:
			return true
		case "":
			if !pluginRequiresProjectActivation(pluginID) {
				return true
			}
		}
		return s.pluginActivatedForProject(ctx, projectID, pluginID)
	})
}
