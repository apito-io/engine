package mcp

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Arguments every tool accepts besides its own params.
var commonArgs = map[string]Param{
	"project_id":                     {Name: "project_id", Type: "string", Description: paramDocs["project_id"]},
	"tenant_id":                      {Name: "tenant_id", Type: "string", Description: paramDocs["tenant_id"]},
	"confirm":                        {Name: "confirm", Type: "boolean", Description: "Must be true for destructive actions (delete, remove, discard, rollback, disconnect). Only set it when the user asked for the removal."},
	"acknowledge_permanent_deletion": {Name: "acknowledge_permanent_deletion", Type: "boolean", Description: "manage_model delete only: true to confirm the model and all its documents are removed after publish."},
}

// toolError is a validation or engine failure the model can act on.
type toolErr struct {
	Error       string   `json:"error"`
	Fix         string   `json:"fix,omitempty"`
	ValidParams []string `json:"valid_params,omitempty"`
	ValidValues []string `json:"valid_values,omitempty"`
	Example     any      `json:"example,omitempty"`
}

func (e *toolErr) asError() error { return fmt.Errorf("%s", e.Error) }

// resolveCall checks the arguments of a call against the tool's spec and
// returns the action plus the GraphQL variables (or local args) to send.
func resolveCall(t ToolSpec, edition string, args map[string]any) (ActionSpec, map[string]any, *toolErr) {
	if args == nil {
		args = map[string]any{}
	}
	actions := t.visibleActions(edition)
	var act ActionSpec
	if t.hasActionArg() {
		names := actionNames(actions)
		raw, _ := args["action"].(string)
		raw = strings.TrimSpace(strings.ToLower(raw))
		if raw == "" {
			return act, nil, &toolErr{Error: t.Name + " needs an action.", ValidValues: names, Fix: "Call " + t.Name + " again with one of the actions.", Example: firstExample(t, actions)}
		}
		found := false
		for _, a := range actions {
			if a.Name == raw {
				act, found = a, true
				break
			}
		}
		if !found {
			e := &toolErr{Error: fmt.Sprintf("%s has no action %q.", t.Name, raw), ValidValues: names, Example: firstExample(t, actions)}
			if s := closest(raw, names); s != "" {
				e.Fix = fmt.Sprintf("Did you mean action %q?", s)
			}
			if other := toolForAction(raw, t.Name); other != "" {
				e.Fix = strings.TrimSpace(e.Fix + " " + other)
			}
			return act, nil, e
		}
	} else {
		act = actions[0]
	}

	params := actionParams(act)
	byName := map[string]Param{}
	allowed := []string{}
	for _, p := range params {
		byName[p.Name] = p
		allowed = append(allowed, p.Name)
	}
	for name, p := range commonArgs {
		if _, ok := byName[name]; !ok {
			byName[name] = p
		}
	}
	sort.Strings(allowed)

	out := map[string]any{}
	for key, value := range args {
		if key == "action" {
			continue
		}
		p, ok := byName[key]
		if !ok {
			e := &toolErr{Error: fmt.Sprintf("%s(action: %q) has no parameter %q.", t.Name, act.Name, key), ValidParams: allowed, Example: exampleFor(t, act)}
			if s := closest(key, allowed); s != "" {
				e.Fix = fmt.Sprintf("Did you mean %q?", s)
			}
			return act, nil, e
		}
		v, err := coerce(value, p)
		if err != nil {
			return act, nil, &toolErr{Error: fmt.Sprintf("%s: %v", key, err), ValidValues: p.Enum, Example: exampleFor(t, act)}
		}
		out[key] = v
	}
	missing := []string{}
	for _, p := range params {
		if _, ok := out[p.Name]; ok {
			continue
		}
		if p.Default != nil {
			out[p.Name] = p.Default
			continue
		}
		if p.Required {
			missing = append(missing, p.Name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return act, nil, &toolErr{
			Error:       fmt.Sprintf("%s(action: %q) is missing %s.", t.Name, act.Name, strings.Join(missing, ", ")),
			Fix:         missingHint(missing),
			ValidParams: allowed,
			Example:     exampleFor(t, act),
		}
	}
	return act, out, nil
}

func missingHint(missing []string) string {
	for _, m := range missing {
		switch m {
		case "model", "from_model", "to_model":
			return "Look up model names with query_schema(action: \"list_models\")."
		case "id":
			return "Look up document ids with query_data(action: \"list\", model)."
		case "field_name":
			return "Look up field identifiers with query_schema(action: \"get_model\", model)."
		case "tenant_id":
			return "Look up tenant ids with query_tenants(action: \"search\")."
		case "plan_hash":
			return "Run manage_relation(action: \"preview_transition\") first; it returns plan_hash."
		case "user_id":
			return "Look up app users with query_app_users(action: \"search\")."
		}
	}
	return ""
}

// gqlVariables turns validated public args into the operation's variables.
func gqlVariables(act ActionSpec, args map[string]any, projectID, tenantID string) map[string]any {
	vars := map[string]any{}
	for k, v := range act.Fixed {
		vars[k] = v
	}
	for _, p := range actionParams(act) {
		key := p.GQLVar
		if key == "" {
			key = p.Name
		}
		if v, ok := args[p.Name]; ok {
			vars[key] = v
			continue
		}
		if p.FromScope {
			switch p.GQLVar {
			case "project_id":
				if projectID != "" {
					vars[key] = projectID
				}
			case "tenant_id":
				if tenantID != "" {
					vars[key] = tenantID
				}
			}
		}
	}
	return vars
}

// coerce accepts the common ways weaker models send values ("50", "true",
// a JSON string for an object) and rejects values outside an enum.
func coerce(v any, p Param) (any, error) {
	switch p.Type {
	case "integer":
		switch n := v.(type) {
		case float64:
			if n != math.Trunc(n) {
				return nil, fmt.Errorf("must be a whole number")
			}
			return int(n), nil
		case int, int64:
			return n, nil
		case string:
			i, err := strconv.Atoi(strings.TrimSpace(n))
			if err != nil {
				return nil, fmt.Errorf("must be a whole number, got %q", n)
			}
			return i, nil
		}
		return nil, fmt.Errorf("must be a whole number")
	case "number":
		switch n := v.(type) {
		case float64, int, int64:
			return n, nil
		case string:
			f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
			if err != nil {
				return nil, fmt.Errorf("must be a number, got %q", n)
			}
			return f, nil
		}
		return nil, fmt.Errorf("must be a number")
	case "boolean":
		switch b := v.(type) {
		case bool:
			return b, nil
		case string:
			switch strings.ToLower(strings.TrimSpace(b)) {
			case "true", "yes", "1":
				return true, nil
			case "false", "no", "0":
				return false, nil
			}
		}
		return nil, fmt.Errorf("must be true or false")
	case "string":
		var s string
		switch x := v.(type) {
		case string:
			s = x
		case float64:
			s = strconv.FormatFloat(x, 'f', -1, 64)
		case bool:
			s = strconv.FormatBool(x)
		default:
			return nil, fmt.Errorf("must be text")
		}
		if len(p.Enum) > 0 {
			for _, e := range p.Enum {
				if strings.EqualFold(e, strings.TrimSpace(s)) {
					return e, nil
				}
			}
			return nil, fmt.Errorf("%q is not allowed; use one of %s", s, strings.Join(p.Enum, ", "))
		}
		return s, nil
	case "array":
		switch x := v.(type) {
		case []any:
			return x, nil
		case string:
			parts := []any{}
			for _, s := range strings.Split(x, ",") {
				if s = strings.TrimSpace(s); s != "" {
					parts = append(parts, s)
				}
			}
			return parts, nil
		}
		return nil, fmt.Errorf("must be a list")
	}
	// object / JSON: accept objects, arrays, or a JSON string.
	if s, ok := v.(string); ok {
		if parsed, ok := parseJSONString(s); ok {
			return parsed, nil
		}
	}
	return v, nil
}

func actionNames(actions []ActionSpec) []string {
	out := []string{}
	for _, a := range actions {
		out = append(out, a.Name)
	}
	return out
}

func firstExample(t ToolSpec, actions []ActionSpec) any {
	for _, a := range actions {
		if a.Example != nil {
			return a.Example
		}
	}
	if len(actions) > 0 {
		return exampleFor(t, actions[0])
	}
	return nil
}

// exampleFor returns the action's example, or one built from its required params.
func exampleFor(t ToolSpec, a ActionSpec) any {
	if a.Example != nil {
		return a.Example
	}
	ex := map[string]any{}
	if t.hasActionArg() {
		ex["action"] = a.Name
	}
	for _, p := range actionParams(a) {
		if p.Required {
			ex[p.Name] = "<" + p.Name + ">"
		}
	}
	if a.destructive() {
		ex["confirm"] = true
	}
	return ex
}

// toolForAction finds another tool that has the action the caller asked for.
func toolForAction(action, except string) string {
	for _, t := range surface {
		if t.Name == except {
			continue
		}
		for _, a := range t.Actions {
			if a.Name == action {
				return fmt.Sprintf("%s has an action %q.", t.Name, action)
			}
		}
	}
	return ""
}

// closest returns the candidate within a small edit distance, if any.
func closest(s string, candidates []string) string {
	best, bestD := "", 4
	for _, c := range candidates {
		if strings.Contains(c, s) || strings.Contains(s, c) {
			return c
		}
		if d := editDistance(s, c); d < bestD {
			best, bestD = c, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
