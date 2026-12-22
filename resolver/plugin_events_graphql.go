package resolver

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/apito-io/engine/events"
	pluginService "github.com/apito-io/engine/services/plugin"
	"github.com/labstack/echo/v4"
	"github.com/tailor-platform/graphql"

	"github.com/apito-io/engine/scaler"
)

// System GraphQL for the console's plugin Events tab. Every call is scoped to the current project:
// a project admin sees and retries only that project's deliveries.

func (s *GraphQLServer) pluginEventsProjectID(p graphql.ResolveParams) (string, error) {
	router, ok := p.Context.Value("router").(echo.Context)
	if !ok {
		return "", errors.New("router context missing")
	}
	cache, err := s.GetApplicationCache(router)
	if err != nil {
		return "", err
	}
	if err := requireProjectAdmin(cache); err != nil {
		return "", err
	}
	if cache == nil || cache.Project == nil || cache.Project.ID == "" {
		return "", errors.New("project is required")
	}
	return cache.Project.ID, nil
}

func pluginIDArg(p graphql.ResolveParams) (string, error) {
	id, _ := p.Args["plugin_id"].(string)
	id = strings.TrimSpace(id)
	if !strings.HasPrefix(id, "hc-") {
		return "", errors.New("plugin_id is required")
	}
	return id, nil
}

func eventIDsArg(p graphql.ResolveParams, name string) []string {
	raw, _ := p.Args[name].([]interface{})
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

// PluginEventTypesResolver lists every registered event type.
func (s *GraphQLServer) PluginEventTypesResolver(p graphql.ResolveParams) (interface{}, error) {
	if _, err := s.pluginEventsProjectID(p); err != nil {
		return nil, err
	}
	out := []map[string]interface{}{}
	for _, t := range events.Types() {
		if t.Name == events.TestPing {
			continue
		}
		out = append(out, map[string]interface{}{"name": t.Name, "scope": string(t.Scope), "description": t.Description})
	}
	return out, nil
}

// PluginEventsResolver returns what a plugin listens to, its recent deliveries and its failed ones.
func (s *GraphQLServer) PluginEventsResolver(p graphql.ResolveParams) (interface{}, error) {
	projectID, err := s.pluginEventsProjectID(p)
	if err != nil {
		return nil, err
	}
	pluginID, err := pluginIDArg(p)
	if err != nil {
		return nil, err
	}
	listens := []map[string]interface{}{}
	sub, ok := subscriptionFor(pluginID)
	if ok {
		for _, pat := range sub.patterns {
			row := map[string]interface{}{"pattern": pat, "description": ""}
			if t, found := events.LookupType(pat); found {
				row["description"] = t.Description
			} else {
				row["description"] = patternDescription(pat)
			}
			listens = append(listens, row)
		}
	}
	out := map[string]interface{}{
		"plugin_id":   pluginID,
		"listens":     ok,
		"legacy":      ok && sub.legacy,
		"scope":       sub.scope,
		"listens_to":  listens,
		"recent":      []PluginEventDelivery{},
		"failed":      []PluginEventFailure{},
		"can_test":    ok && !sub.legacy,
		"has_handler": ok && sub.handler != "",
	}
	if s.pluginEvents != nil {
		out["recent"] = s.pluginEvents.recentFor(pluginID, projectID)
		out["failed"] = s.pluginEvents.failedFor(p.Context, pluginID, projectID)
	}
	return toPlainJSON(out), nil
}

// PluginEventFailureCountsResolver returns, for every plugin that listens to events, its number of
// failed deliveries in this project (0 included, so the console can tag listening plugins).
func (s *GraphQLServer) PluginEventFailureCountsResolver(p graphql.ResolveParams) (interface{}, error) {
	projectID, err := s.pluginEventsProjectID(p)
	if err != nil {
		return nil, err
	}
	counts := map[string]interface{}{}
	if s.pluginEvents == nil {
		return counts, nil
	}
	ids := append(pluginService.EventPluginIDs(), pluginService.PluginIDsWithCapability(pluginService.CapEventSink)...)
	for _, id := range ids {
		if _, listens := subscriptionFor(id); listens {
			counts[id] = len(s.pluginEvents.failedFor(p.Context, id, projectID))
		}
	}
	return counts, nil
}

// RetryPluginEventsResolver sends failed events again (all of this project's when ids is empty).
func (s *GraphQLServer) RetryPluginEventsResolver(p graphql.ResolveParams) (interface{}, error) {
	projectID, err := s.pluginEventsProjectID(p)
	if err != nil {
		return nil, err
	}
	pluginID, err := pluginIDArg(p)
	if err != nil {
		return nil, err
	}
	if s.pluginEvents == nil {
		return 0, nil
	}
	return s.pluginEvents.retry(p.Context, pluginID, projectID, eventIDsArg(p, "ids")), nil
}

// DiscardPluginEventsResolver deletes failed events (all of this project's when ids is empty).
func (s *GraphQLServer) DiscardPluginEventsResolver(p graphql.ResolveParams) (interface{}, error) {
	projectID, err := s.pluginEventsProjectID(p)
	if err != nil {
		return nil, err
	}
	pluginID, err := pluginIDArg(p)
	if err != nil {
		return nil, err
	}
	if s.pluginEvents == nil {
		return 0, nil
	}
	return len(s.pluginEvents.takeFailed(p.Context, pluginID, projectID, eventIDsArg(p, "ids"))), nil
}

// SendPluginTestEventResolver delivers a test.ping to the plugin now.
func (s *GraphQLServer) SendPluginTestEventResolver(p graphql.ResolveParams) (interface{}, error) {
	projectID, err := s.pluginEventsProjectID(p)
	if err != nil {
		return nil, err
	}
	pluginID, err := pluginIDArg(p)
	if err != nil {
		return nil, err
	}
	if !s.pluginActivatedForProject(p.Context, projectID, pluginID) {
		return nil, errors.New("turn the plugin on for this project first")
	}
	actor, _ := p.Context.Value("user_id").(string)
	if s.pluginEvents == nil {
		return nil, errors.New("events are not available")
	}
	if err := s.pluginEvents.sendTest(p.Context, pluginID, projectID, actor); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}, nil
	}
	return map[string]interface{}{"ok": true}, nil
}

func pluginEventQueryFields(s *GraphQLServer) graphql.Fields {
	pluginArg := graphql.FieldConfigArgument{"plugin_id": &graphql.ArgumentConfig{Type: graphql.NewNonNull(graphql.String)}}
	return graphql.Fields{
		"pluginEventTypes": &graphql.Field{
			Type:        scaler.ScalarJSON,
			Description: "Every event type plugins can listen to.",
			Resolve:     s.PluginEventTypesResolver,
		},
		"pluginEvents": &graphql.Field{
			Type:        scaler.ScalarJSON,
			Description: "What a plugin listens to, its recent deliveries and failed deliveries in this project.",
			Args:        pluginArg,
			Resolve:     s.PluginEventsResolver,
		},
		"pluginEventFailureCounts": &graphql.Field{
			Type:        scaler.ScalarJSON,
			Description: "Every plugin that listens to events, with its failed deliveries in this project (0 included).",
			Resolve:     s.PluginEventFailureCountsResolver,
		},
	}
}

func pluginEventMutationFields(s *GraphQLServer) graphql.Fields {
	idsArgs := graphql.FieldConfigArgument{
		"plugin_id": &graphql.ArgumentConfig{Type: graphql.NewNonNull(graphql.String)},
		"ids":       &graphql.ArgumentConfig{Type: graphql.NewList(graphql.String), Description: "Event ids; empty means all failed events of this project."},
	}
	return graphql.Fields{
		"retryPluginEvents": &graphql.Field{
			Type:        graphql.Int,
			Description: "Send failed events to the plugin again. Returns how many were queued.",
			Args:        idsArgs,
			Resolve:     s.RetryPluginEventsResolver,
		},
		"discardPluginEvents": &graphql.Field{
			Type:        graphql.Int,
			Description: "Delete failed events. Returns how many were deleted.",
			Args:        idsArgs,
			Resolve:     s.DiscardPluginEventsResolver,
		},
		"sendPluginTestEvent": &graphql.Field{
			Type:        scaler.ScalarJSON,
			Description: "Deliver a test event to the plugin now.",
			Args:        graphql.FieldConfigArgument{"plugin_id": &graphql.ArgumentConfig{Type: graphql.NewNonNull(graphql.String)}},
			Resolve:     s.SendPluginTestEventResolver,
		},
	}
}

// toPlainJSON round-trips v through JSON so the JSON scalar sees maps, slices and scalars only.
func toPlainJSON(v interface{}) interface{} {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// patternDescription describes a wildcard pattern: "*" or "invoice.*".
func patternDescription(pat string) string {
	if pat == "*" {
		return "Every event."
	}
	if family, ok := strings.CutSuffix(pat, ".*"); ok && family != "" {
		return "Every " + strings.ReplaceAll(family, "_", " ") + " event."
	}
	return ""
}
