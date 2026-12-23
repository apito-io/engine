package plugin

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Record fields are values a plugin keeps on a host record (a tenant, a subscription, ...).
// The host stores them under the plugin's id, shows them in its forms and lists, and passes
// them to the plugin in billing checks and events. The host never reads their meaning.
//
//	contributions:
//	  record_fields:
//	    - entity: tenant
//	      key: seller
//	      label: Seller
//	      type: select
//	      options: {rest: /seller/options}
//	      list_column: true
//	      filter: true
const (
	RecordFieldText    = "text"
	RecordFieldSelect  = "select"
	RecordFieldNumber  = "number"
	RecordFieldMoney   = "money"
	RecordFieldDate    = "date"
	RecordFieldBoolean = "boolean"
)

// recordFieldTextMax bounds a text or select value.
const recordFieldTextMax = 2000

var (
	recordEntityPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	recordKeyPattern    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	allowedRecordTypes  = map[string]struct{}{
		RecordFieldText: {}, RecordFieldSelect: {}, RecordFieldNumber: {},
		RecordFieldMoney: {}, RecordFieldDate: {}, RecordFieldBoolean: {},
	}
)

// RecordFieldContribution declares one field on one host entity.
type RecordFieldContribution struct {
	Entity string `json:"entity" yaml:"entity"`
	Key    string `json:"key" yaml:"key"`
	Label  string `json:"label" yaml:"label"`
	Type   string `json:"type" yaml:"type"`
	Help   string `json:"help,omitempty" yaml:"help,omitempty"`
	// Options feed a select: fixed values, or a GET route of the plugin's REST API that
	// answers [{value, label}] (the console calls it with the user's session).
	Options    *RecordFieldOptions `json:"options,omitempty" yaml:"options,omitempty"`
	Required   bool                `json:"required,omitempty" yaml:"required,omitempty"`
	ReadOnly   bool                `json:"read_only,omitempty" yaml:"read_only,omitempty"`
	ListColumn bool                `json:"list_column,omitempty" yaml:"list_column,omitempty"`
	Filter     bool                `json:"filter,omitempty" yaml:"filter,omitempty"`
}

// RecordFieldOptions lists a select's choices.
type RecordFieldOptions struct {
	REST   string              `json:"rest,omitempty" yaml:"rest,omitempty"`
	Values []RecordFieldOption `json:"values,omitempty" yaml:"values,omitempty"`
}

// RecordFieldOption is one fixed choice.
type RecordFieldOption struct {
	Value string `json:"value" yaml:"value"`
	Label string `json:"label,omitempty" yaml:"label,omitempty"`
}

// RegisteredRecordField is a declared field with the plugin that owns it.
type RegisteredRecordField struct {
	PluginID string                  `json:"plugin_id"`
	Field    RecordFieldContribution `json:"field"`
}

// ValidateRecordFields checks every field of one plugin.
func ValidateRecordFields(fields []RecordFieldContribution) error {
	seen := map[string]struct{}{}
	for _, f := range fields {
		if !recordEntityPattern.MatchString(f.Entity) {
			return fmt.Errorf("record field entity %q is invalid", f.Entity)
		}
		if !recordKeyPattern.MatchString(f.Key) {
			return fmt.Errorf("record field key %q is invalid", f.Key)
		}
		id := f.Entity + "." + f.Key
		if _, dup := seen[id]; dup {
			return fmt.Errorf("record field %s is declared twice", id)
		}
		seen[id] = struct{}{}
		if strings.TrimSpace(f.Label) == "" {
			return fmt.Errorf("record field %s needs a label", id)
		}
		if _, ok := allowedRecordTypes[f.Type]; !ok {
			return fmt.Errorf("record field %s type %q is not supported", id, f.Type)
		}
		if f.Type == RecordFieldSelect {
			if f.Options == nil || (f.Options.REST == "" && len(f.Options.Values) == 0) {
				return fmt.Errorf("record field %s is a select and needs options", id)
			}
		}
		if f.Options != nil && f.Options.REST != "" && !strings.HasPrefix(f.Options.REST, "/") {
			return fmt.Errorf("record field %s options.rest must be a route path such as /items/options", id)
		}
	}
	return nil
}

// NormalizeRecordFields trims and lower-cases identity fields.
func NormalizeRecordFields(in []RecordFieldContribution) []RecordFieldContribution {
	if in == nil {
		return nil
	}
	out := make([]RecordFieldContribution, 0, len(in))
	for _, f := range in {
		f.Entity = strings.ToLower(strings.TrimSpace(f.Entity))
		f.Key = strings.ToLower(strings.TrimSpace(f.Key))
		f.Label = strings.TrimSpace(f.Label)
		f.Type = strings.ToLower(strings.TrimSpace(f.Type))
		if f.Type == "" {
			f.Type = RecordFieldText
		}
		f.Help = strings.TrimSpace(f.Help)
		if f.Options != nil {
			o := *f.Options
			o.REST = strings.TrimSpace(o.REST)
			o.Values = append([]RecordFieldOption{}, f.Options.Values...)
			f.Options = &o
		}
		out = append(out, f)
	}
	return out
}

func cloneRecordFields(in []RecordFieldContribution) []RecordFieldContribution {
	if in == nil {
		return nil
	}
	out := make([]RecordFieldContribution, len(in))
	for i, f := range in {
		if f.Options != nil {
			o := *f.Options
			o.Values = append([]RecordFieldOption{}, f.Options.Values...)
			f.Options = &o
		}
		out[i] = f
	}
	return out
}

// RecordFieldsFor lists the declared fields of an entity across loaded plugins,
// ordered by plugin id, then by declaration order.
func RecordFieldsFor(entity string) []RegisteredRecordField {
	entity = strings.ToLower(strings.TrimSpace(entity))
	capMu.RLock()
	defer capMu.RUnlock()
	ids := make([]string, 0, len(contribIndex))
	for id, c := range contribIndex {
		if c != nil && len(c.RecordFields) > 0 {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := []RegisteredRecordField{}
	for _, id := range ids {
		for _, f := range contribIndex[id].RecordFields {
			if f.Entity == entity {
				out = append(out, RegisteredRecordField{PluginID: id, Field: cloneRecordFields([]RecordFieldContribution{f})[0]})
			}
		}
	}
	return out
}

func recordFieldSpec(pluginID, entity, key string) (RecordFieldContribution, bool) {
	capMu.RLock()
	defer capMu.RUnlock()
	c := contribIndex[pluginID]
	if c == nil {
		return RecordFieldContribution{}, false
	}
	for _, f := range c.RecordFields {
		if f.Entity == entity && f.Key == key {
			return f, true
		}
	}
	return RecordFieldContribution{}, false
}

// RecordFieldValues are a record's plugin fields: plugin id → key → value.
type RecordFieldValues map[string]map[string]interface{}

// ValidateRecordFieldValues checks incoming values for an entity against the declared fields.
// A nil value clears the field. Values for plugins or keys that are not declared are refused,
// so a client can't store data nobody owns. readOnlyAllowed lets the owning plugin write its
// read-only fields through its engine access.
func ValidateRecordFieldValues(entity string, in RecordFieldValues, readOnlyAllowed func(pluginID string) bool) error {
	entity = strings.ToLower(strings.TrimSpace(entity))
	for pluginID, values := range in {
		for key, v := range values {
			spec, ok := recordFieldSpec(pluginID, entity, key)
			if !ok {
				return fmt.Errorf("%s field %s.%s is not declared by an installed plugin", entity, pluginID, key)
			}
			if spec.ReadOnly && (readOnlyAllowed == nil || !readOnlyAllowed(pluginID)) {
				return fmt.Errorf("%s field %q is read-only", entity, spec.Label)
			}
			if v == nil {
				if spec.Required {
					return fmt.Errorf("%s field %q is required", entity, spec.Label)
				}
				continue
			}
			if err := checkRecordFieldValue(spec, v); err != nil {
				return fmt.Errorf("%s field %q: %w", entity, spec.Label, err)
			}
		}
	}
	return nil
}

func checkRecordFieldValue(spec RecordFieldContribution, v interface{}) error {
	switch spec.Type {
	case RecordFieldText, RecordFieldSelect:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("must be text")
		}
		if len(s) > recordFieldTextMax {
			return fmt.Errorf("is longer than %d characters", recordFieldTextMax)
		}
		if spec.Type == RecordFieldSelect && spec.Options != nil && spec.Options.REST == "" && s != "" {
			for _, o := range spec.Options.Values {
				if o.Value == s {
					return nil
				}
			}
			return fmt.Errorf("%q is not one of the choices", s)
		}
	case RecordFieldNumber, RecordFieldMoney:
		n, ok := toFloat(v)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return fmt.Errorf("must be a number")
		}
	case RecordFieldBoolean:
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("must be true or false")
		}
	case RecordFieldDate:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("must be a date")
		}
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			if _, err := time.Parse("2006-01-02", s); err != nil {
				return fmt.Errorf("must be a date (YYYY-MM-DD or RFC 3339)")
			}
		}
	}
	return nil
}

func toFloat(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

// MergeRecordFieldValues applies incoming values onto current ones. A nil value removes the
// key and an empty plugin map is dropped. Plugins not named in incoming keep their values,
// even when they are no longer installed.
func MergeRecordFieldValues(current, incoming RecordFieldValues) RecordFieldValues {
	out := RecordFieldValues{}
	for pid, vals := range current {
		m := map[string]interface{}{}
		for k, v := range vals {
			m[k] = v
		}
		out[pid] = m
	}
	for pid, vals := range incoming {
		m := out[pid]
		if m == nil {
			m = map[string]interface{}{}
		}
		for k, v := range vals {
			if v == nil {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		if len(m) == 0 {
			delete(out, pid)
		} else {
			out[pid] = m
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ParseRecordFieldValues reads a GraphQL JSON argument ({"plugin": {"key": value}}).
func ParseRecordFieldValues(raw interface{}) (RecordFieldValues, error) {
	if raw == nil {
		return nil, nil
	}
	if s, ok := raw.(string); ok {
		if strings.TrimSpace(s) == "" {
			return nil, nil
		}
		var decoded interface{}
		if err := json.Unmarshal([]byte(s), &decoded); err != nil {
			return nil, fmt.Errorf("plugin_fields is not valid JSON: %w", err)
		}
		raw = decoded
	}
	top, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("plugin_fields must be an object of plugin id → fields")
	}
	out := RecordFieldValues{}
	for pid, v := range top {
		if v == nil {
			continue
		}
		vals, ok := v.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("plugin_fields.%s must be an object", pid)
		}
		m := make(map[string]interface{}, len(vals))
		for k, x := range vals {
			m[k] = x
		}
		out[strings.TrimSpace(pid)] = m
	}
	return out, nil
}
