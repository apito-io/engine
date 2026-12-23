package plugin

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// BillingContractVersion is the version of the billing block plugins declare.
const BillingContractVersion = 1

const (
	billingTimeoutDefault = 5 * time.Second
	billingTimeoutMax     = 30 * time.Second
)

// Billing check decisions a plugin answers with.
const (
	BillingAllow = "allow"
	BillingDeny  = "deny"
)

var billingActionPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.([a-z][a-z0-9_]*|\*))+$`)

// BillingContribution lets a plugin approve or refuse host billing changes before they are
// written. The host names the actions (for example subscription.create); open-core never
// does. A plugin may also patch the change: the host decides which keys a patch may set.
//
//	contributions:
//	  billing:
//	    contract_version: 1
//	    handler: billing_check
//	    on: [subscription.create, subscription.update]
//	    timeout_ms: 5000
type BillingContribution struct {
	ContractVersion int      `json:"contract_version" yaml:"contract_version"`
	Handler         string   `json:"handler" yaml:"handler"`
	On              []string `json:"on" yaml:"on"`
	TimeoutMS       int      `json:"timeout_ms,omitempty" yaml:"timeout_ms,omitempty"`
}

// ValidateBillingContribution checks version, handler and actions.
func ValidateBillingContribution(c *BillingContribution) error {
	if c == nil {
		return fmt.Errorf("billing contribution is nil")
	}
	if c.ContractVersion != BillingContractVersion {
		return fmt.Errorf("billing contract_version %d is not supported (want %d)", c.ContractVersion, BillingContractVersion)
	}
	if !handlerNamePattern.MatchString(c.Handler) {
		return fmt.Errorf("billing handler %q is invalid", c.Handler)
	}
	if len(c.On) == 0 {
		return fmt.Errorf("billing on needs at least one action")
	}
	for _, a := range c.On {
		if !billingActionPattern.MatchString(a) {
			return fmt.Errorf("billing action %q is invalid (such as subscription.create or subscription.*)", a)
		}
	}
	if c.TimeoutMS < 0 || time.Duration(c.TimeoutMS)*time.Millisecond > billingTimeoutMax {
		return fmt.Errorf("billing timeout_ms must be between 0 and %d", billingTimeoutMax.Milliseconds())
	}
	return nil
}

// NormalizeBillingContribution trims fields and drops duplicate actions.
func NormalizeBillingContribution(c *BillingContribution) *BillingContribution {
	if c == nil {
		return nil
	}
	out := &BillingContribution{ContractVersion: c.ContractVersion, Handler: strings.TrimSpace(c.Handler), TimeoutMS: c.TimeoutMS}
	seen := map[string]struct{}{}
	for _, a := range c.On {
		a = strings.ToLower(strings.TrimSpace(a))
		if a == "" {
			continue
		}
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a] = struct{}{}
		out.On = append(out.On, a)
	}
	return out
}

func cloneBilling(c *BillingContribution) *BillingContribution {
	if c == nil {
		return nil
	}
	out := *c
	out.On = append([]string{}, c.On...)
	return &out
}

// Timeout is the wait for one check.
func (c *BillingContribution) Timeout() time.Duration {
	if c == nil || c.TimeoutMS <= 0 {
		return billingTimeoutDefault
	}
	return time.Duration(c.TimeoutMS) * time.Millisecond
}

// Covers reports whether the block asks to check the action (exact or family.*).
func (c *BillingContribution) Covers(action string) bool {
	if c == nil {
		return false
	}
	for _, a := range c.On {
		if a == action {
			return true
		}
		if strings.HasSuffix(a, ".*") && strings.HasPrefix(action, strings.TrimSuffix(a, "*")) {
			return true
		}
	}
	return false
}

// BillingCheckers lists plugins whose billing block covers the action, ordered by plugin id.
func BillingCheckers(action string) []string {
	action = strings.ToLower(strings.TrimSpace(action))
	capMu.RLock()
	defer capMu.RUnlock()
	out := []string{}
	for id, c := range contribIndex {
		if c != nil && c.Billing.Covers(action) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// BillingFor returns a plugin's billing block, or nil.
func BillingFor(pluginID string) *BillingContribution {
	c := ContributionsFor(strings.TrimSpace(pluginID))
	if c == nil {
		return nil
	}
	return c.Billing
}

// BillingCheckRequest is what the host asks. Current and Proposed are the record before and
// after the change, as the host's GraphQL shows it. PluginFields are the record's plugin fields
// after the change, for every plugin; each plugin is sent the whole map.
type BillingCheckRequest struct {
	Action       string                 `json:"action"`
	ProjectID    string                 `json:"project_id,omitempty"`
	TenantID     string                 `json:"tenant_id,omitempty"`
	RecordID     string                 `json:"record_id,omitempty"`
	Current      map[string]interface{} `json:"current,omitempty"`
	Proposed     map[string]interface{} `json:"proposed,omitempty"`
	PluginFields RecordFieldValues      `json:"plugin_fields,omitempty"`
	// RelatedFields are the plugin fields of related records, by entity (for a subscription
	// check, "tenant" holds the tenant's fields).
	RelatedFields map[string]RecordFieldValues `json:"related_fields,omitempty"`
	Actor         map[string]interface{}       `json:"actor,omitempty"`
	// PatchKeys are the record keys a plugin may set in its answer (host-chosen).
	PatchKeys []string `json:"patch_keys,omitempty"`
}

// ToArgs is the handler argument: {"check": request}.
func (r BillingCheckRequest) ToArgs() map[string]interface{} {
	check := map[string]interface{}{"action": r.Action}
	put := func(k string, v interface{}) {
		if v == nil {
			return
		}
		if s, ok := v.(string); ok && s == "" {
			return
		}
		check[k] = v
	}
	put("project_id", r.ProjectID)
	put("tenant_id", r.TenantID)
	put("record_id", r.RecordID)
	if r.Current != nil {
		check["current"] = r.Current
	}
	if r.Proposed != nil {
		check["proposed"] = r.Proposed
	}
	if len(r.PluginFields) > 0 {
		check["plugin_fields"] = recordFieldValuesArg(r.PluginFields)
	}
	if len(r.RelatedFields) > 0 {
		related := map[string]interface{}{}
		for entity, vals := range r.RelatedFields {
			if len(vals) > 0 {
				related[entity] = recordFieldValuesArg(vals)
			}
		}
		if len(related) > 0 {
			check["related_fields"] = related
		}
	}
	if r.Actor != nil {
		check["actor"] = r.Actor
	}
	if len(r.PatchKeys) > 0 {
		keys := make([]interface{}, len(r.PatchKeys))
		for i, k := range r.PatchKeys {
			keys[i] = k
		}
		check["patch_keys"] = keys
	}
	return map[string]interface{}{"check": check}
}

// recordFieldValuesArg copies values into plain maps for the plugin call.
func recordFieldValuesArg(in RecordFieldValues) map[string]interface{} {
	out := map[string]interface{}{}
	for pid, vals := range in {
		m := map[string]interface{}{}
		for k, v := range vals {
			m[k] = v
		}
		out[pid] = m
	}
	return out
}

// BillingOutcome is the combined answer of every checking plugin.
type BillingOutcome struct {
	Allowed  bool
	DeniedBy string
	Message  string
	// Patch sets record keys (only PatchKeys). PluginFields are the checking plugins' own
	// field changes (a plugin may only change its own fields).
	Patch        map[string]interface{}
	PluginFields RecordFieldValues
}

// BillingCallFunc calls one plugin's handler and returns its decoded result.
type BillingCallFunc func(ctx context.Context, pluginID, handler string, args map[string]interface{}, timeout time.Duration) (map[string]interface{}, error)

// RunBillingChecks asks every plugin that covers req.Action and is activated in req.ProjectID
// (active(pluginID); nil asks all), in plugin id order. The first refusal wins. A plugin that
// does not answer refuses the change when involved(pluginID) is true (the record carries or
// gets that plugin's fields); otherwise it is skipped, so a plugin being down never blocks
// records it has nothing to do with. A plugin that is not activated in the project is never
// asked, whatever fields the record carries: it does not work in that project.
func RunBillingChecks(ctx context.Context, req BillingCheckRequest, involved, active func(pluginID string) bool, call BillingCallFunc) (*BillingOutcome, error) {
	out := &BillingOutcome{Allowed: true}
	if call == nil {
		return out, nil
	}
	allowedKeys := map[string]struct{}{}
	for _, k := range req.PatchKeys {
		allowedKeys[k] = struct{}{}
	}
	for _, pid := range BillingCheckers(req.Action) {
		bc := BillingFor(pid)
		if bc == nil || (active != nil && !active(pid)) {
			continue
		}
		res, err := call(ctx, pid, bc.Handler, req.ToArgs(), bc.Timeout())
		if err != nil {
			if involved != nil && involved(pid) {
				return &BillingOutcome{DeniedBy: pid, Message: fmt.Sprintf("%s is not answering, so this change can't be checked. Try again in a moment.", pid)}, nil
			}
			continue
		}
		decision, _ := res["decision"].(string)
		msg, _ := res["message"].(string)
		switch strings.ToLower(strings.TrimSpace(decision)) {
		case BillingAllow:
		case BillingDeny:
			if strings.TrimSpace(msg) == "" {
				msg = "This change was refused by " + pid + "."
			}
			return &BillingOutcome{DeniedBy: pid, Message: strings.TrimSpace(msg)}, nil
		default:
			return &BillingOutcome{DeniedBy: pid, Message: fmt.Sprintf("%s gave no decision for this change.", pid)}, nil
		}
		if patch, ok := res["patch"].(map[string]interface{}); ok {
			for k, v := range patch {
				if _, ok := allowedKeys[k]; !ok {
					return nil, fmt.Errorf("%s tried to change %q, which a billing check may not set", pid, k)
				}
				if prev, set := out.Patch[k]; set && !reflect.DeepEqual(prev, v) {
					return nil, fmt.Errorf("plugins disagree on %q for this change", k)
				}
				if out.Patch == nil {
					out.Patch = map[string]interface{}{}
				}
				out.Patch[k] = v
			}
		}
		if own, ok := res["plugin_fields"].(map[string]interface{}); ok && len(own) > 0 {
			if out.PluginFields == nil {
				out.PluginFields = RecordFieldValues{}
			}
			m := map[string]interface{}{}
			for k, v := range own {
				m[k] = v
			}
			out.PluginFields[pid] = m
		}
	}
	return out, nil
}

var billingLocks sync.Map // key → *sync.Mutex

// LockBillingTarget serializes billing checks and writes for one record (for example
// "subscription:<id>"), so two changes can't both pass a check on the same old state.
func LockBillingTarget(key string) func() {
	v, _ := billingLocks.LoadOrStore(key, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}
