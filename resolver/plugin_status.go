package resolver

import (
	"errors"
	"strings"

	pluginService "github.com/apito-io/engine/services/plugin"
	"github.com/labstack/echo/v4"
	"github.com/tailor-platform/graphql"
)

// PluginStatus is one plugin's state for the caller's project: whether this engine has it
// installed, whether its process is running, and whether it is activated in the project.
// A caller uses it to check that a plugin works for one project (and that it can reach it).
type PluginStatus struct {
	PluginID  string `json:"plugin_id"`
	ProjectID string `json:"project_id"`
	Title     string `json:"title,omitempty"`
	Version   string `json:"version,omitempty"`
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Activated bool   `json:"activated"`
}

var pluginStatusObject = graphql.NewObject(graphql.ObjectConfig{
	Name:        "PluginStatus",
	Description: "One plugin's state for the current project.",
	Fields: graphql.Fields{
		"plugin_id":  &graphql.Field{Type: graphql.NewNonNull(graphql.String)},
		"project_id": &graphql.Field{Type: graphql.NewNonNull(graphql.String)},
		"title":      &graphql.Field{Type: graphql.String},
		"version":    &graphql.Field{Type: graphql.String},
		"installed":  &graphql.Field{Type: graphql.NewNonNull(graphql.Boolean), Description: "This engine has the plugin installed."},
		"running":    &graphql.Field{Type: graphql.NewNonNull(graphql.Boolean), Description: "The plugin's process is running."},
		"activated":  &graphql.Field{Type: graphql.NewNonNull(graphql.Boolean), Description: "The plugin is activated in this project."},
	},
})

func (s *GraphQLServer) pluginStatusField() *graphql.Field {
	return &graphql.Field{
		Name:        "PluginStatus",
		Description: "Whether a plugin is installed, running and activated in the current project.",
		Type:        graphql.NewNonNull(pluginStatusObject),
		Args: graphql.FieldConfigArgument{
			"plugin_id": &graphql.ArgumentConfig{Type: graphql.NewNonNull(graphql.String)},
		},
		Resolve: s.PluginStatusResolverFn,
	}
}

// PluginStatusResolverFn answers pluginStatus(plugin_id) for the project of the request.
func (s *GraphQLServer) PluginStatusResolverFn(p graphql.ResolveParams) (interface{}, error) {
	router, ok := p.Context.Value("router").(echo.Context)
	if !ok {
		return nil, errors.New("router context missing")
	}
	if err := requireAccessCapability(router, CapPluginsRead); err != nil {
		return nil, err
	}
	pluginID, _ := p.Args["plugin_id"].(string)
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return nil, errors.New("plugin_id is required")
	}
	cache, err := s.GetApplicationCache(router)
	if err != nil {
		return nil, err
	}
	if cache == nil || cache.Project == nil {
		return nil, errors.New("pluginStatus needs a project")
	}
	return s.pluginStatus(pluginID, cache.Project.ID, isProjectPluginActivated(cache.Project, pluginID)), nil
}

func (s *GraphQLServer) pluginStatus(pluginID, projectID string, activated bool) *PluginStatus {
	st := &PluginStatus{PluginID: pluginID, ProjectID: projectID, Activated: activated}
	if s != nil && s.Cfg != nil {
		if registry, err := pluginService.LoadHashiCorpPluginRegistry(s.Cfg); err == nil {
			if d := registry[pluginID]; d != nil {
				st.Installed = true
				st.Title = d.Title
				st.Version = d.Version
			}
		}
	}
	if loaded := s.tryGetPluginNoBlock(pluginID); loaded != nil && loaded.Client != nil && !loaded.Client.Exited() {
		st.Running = true
		if st.Version == "" && loaded.PluginConfigurations != nil {
			st.Version = loaded.PluginConfigurations.Version
		}
	}
	return st
}
