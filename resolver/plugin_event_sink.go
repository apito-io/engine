package resolver

import (
	"context"
	"strings"

	"github.com/apito-io/engine/events"
	"github.com/apito-io/engine/models"
	pluginService "github.com/apito-io/engine/services/plugin"
)

var defaultOrderModels = map[string]struct{}{
	"order":    {},
	"orders":   {},
	"invoice":  {},
	"invoices": {},
}

// legacySinkEventTypes maps the old system.events names to typed events.
var legacySinkEventTypes = map[string]string{
	"signup": events.UserSignedUp,
	"error":  events.ErrorRaised,
}

// NotifyEventSinkPlugins publishes an event under its old system.events name.
//
// Deprecated: publish a typed event with PublishProjectEvent. Plugins that still declare only
// system.events receive these through the event hub with their old names and payloads.
func (s *GraphQLServer) NotifyEventSinkPlugins(ctx context.Context, projectID, event string, payload map[string]interface{}) {
	if s == nil || projectID == "" || event == "" {
		return
	}
	typ, ok := legacySinkEventTypes[strings.ToLower(strings.TrimSpace(event))]
	if !ok {
		return
	}
	s.PublishProjectEvent(ctx, typ, projectID, payload)
}

// notifyDocumentEventSink publishes document.created|updated|deleted for a saved record.
// node is the saved record; deletes pass the removed record. PublishEvent turns it into JSON
// values the same way realtime clients receive it.
func (s *GraphQLServer) notifyDocumentEventSink(ctx context.Context, projectID, model, changeEvent, id string, node interface{}) {
	if projectID == "" || model == "" {
		return
	}
	typ := documentEventType(changeEvent)
	if typ == "" {
		return
	}
	s.PublishProjectEvent(ctx, typ, projectID, map[string]interface{}{
		"model":    model,
		"change":   changeEvent,
		"id":       id,
		"document": node,
	})
}

func documentEventType(changeEvent string) string {
	switch strings.ToUpper(strings.TrimSpace(changeEvent)) {
	case "CREATED", "CREATE":
		return events.DocumentCreated
	case "UPDATED", "UPDATE":
		return events.DocumentUpdated
	case "DELETED", "DELETE":
		return events.DocumentDeleted
	}
	return ""
}

func isOrderModelName(model string) bool {
	key := strings.ToLower(strings.TrimSpace(model))
	_, ok := defaultOrderModels[key]
	return ok
}

func activatedEventSinkIDs(project *models.Project) []string {
	if project == nil {
		return nil
	}
	var ids []string
	for _, p := range project.Plugins {
		if p == nil || !isSavedPluginActivated(p) {
			continue
		}
		if pluginService.HasCapability(p.ID, pluginService.CapEventSink) {
			ids = append(ids, p.ID)
		}
	}
	return ids
}
