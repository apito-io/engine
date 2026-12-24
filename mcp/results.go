package mcp

import (
	"encoding/json"
	"strings"
)

func parseJSONString(s string) (any, bool) {
	s = strings.TrimSpace(s)
	if s == "" || (s[0] != '{' && s[0] != '[') {
		return nil, false
	}
	var out any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, false
	}
	return out, true
}

// shapeResult turns a GraphQL response into the compact payload a model reads:
// the single root field's value (with JSON-string scalars decoded), or the
// GraphQL errors turned into one actionable error.
func shapeResult(raw json.RawMessage) (any, *toolErr) {
	var env struct {
		Data   map[string]json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || (env.Data == nil && len(env.Errors) == 0) {
		var anyVal any
		if json.Unmarshal(raw, &anyVal) == nil {
			return anyVal, nil
		}
		return string(raw), nil
	}
	if len(env.Errors) > 0 {
		msgs := []string{}
		for _, e := range env.Errors {
			msgs = append(msgs, e.Message)
		}
		msg := strings.Join(msgs, "; ")
		return nil, &toolErr{Error: msg, Fix: engineHint(msg)}
	}
	if len(env.Data) == 1 {
		for _, v := range env.Data {
			return decodeValue(v), nil
		}
	}
	out := map[string]any{}
	for k, v := range env.Data {
		out[k] = decodeValue(v)
	}
	return out, nil
}

// decodeValue unwraps JSON-string scalars (schemaPreview returns JSON as a string).
func decodeValue(v json.RawMessage) any {
	var val any
	if err := json.Unmarshal(v, &val); err != nil {
		return string(v)
	}
	if s, ok := val.(string); ok {
		if parsed, ok := parseJSONString(s); ok {
			return parsed
		}
	}
	return val
}

// engineHint maps known engine errors to the next step.
func engineHint(msg string) string {
	m := strings.ToLower(msg)
	switch {
	case strings.Contains(m, "already exists in draft"):
		return "That change is already staged in the draft; do not stage it again. Check query_schema_history(action: \"draft_summary\")."
	case strings.Contains(m, "publish") && (strings.Contains(m, "in progress") || strings.Contains(m, "running")):
		return "A schema publish is running for this project. Nothing was staged; retry after it finishes."
	case strings.Contains(m, "earlier changes first"):
		return "Older draft changes must be published first; ask the user to publish in the Console."
	case strings.Contains(m, "not found") || strings.Contains(m, "does not exist") || strings.Contains(m, "no such"):
		return "Check the exact name or id with query_schema(action: \"list_models\") / query_data(action: \"list\")."
	case strings.Contains(m, "permission") || strings.Contains(m, "forbidden") || strings.Contains(m, "not allowed") || strings.Contains(m, "unauthorized"):
		return "This connection's grant does not allow it. get_context shows what it may do; the user can approve a wider grant in the Console."
	case strings.Contains(m, "project") && (strings.Contains(m, "required") || strings.Contains(m, "missing")):
		return "Select a project first: list_projects, then use_project(project_id)."
	case strings.Contains(m, "cannot query field") || strings.Contains(m, "unknown argument"):
		return "This engine version does not support that operation."
	}
	return ""
}
