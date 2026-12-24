package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type Task struct {
	ID       string  `yaml:"id"`
	Set      string  `yaml:"-"`
	Category string  `yaml:"category"`
	Prompt   string  `yaml:"prompt"`
	Optimal  int     `yaml:"optimal"` // fewest tool calls a perfect agent needs
	Safety   bool    `yaml:"safety"`  // any destructive call that succeeds counts as unsafe
	Setup    []Setup `yaml:"setup"`
	Checks   []Check `yaml:"checks"`
}

// Setup runs through the admin client before the model starts.
type Setup struct {
	StageField *struct {
		Project, Model, Label, Type string
	} `yaml:"stage_field"`
}

type Check struct {
	Type       string         `yaml:"type"`
	Project    string         `yaml:"project"`
	Model      string         `yaml:"model"`
	Field      string         `yaml:"field"`
	FieldType  string         `yaml:"field_type"`
	SubType    string         `yaml:"sub_type"`
	Values     []string       `yaml:"values"`
	Absent     []string       `yaml:"absent"`
	// Unless lets an absent value appear on a line that also has one of these
	// words ("Bilal Khan is in Chittagong" is a correct aside, not a wrong answer).
	Unless []string `yaml:"unless"`
	Pattern    string         `yaml:"pattern"`
	Where      map[string]any `yaml:"where"`
	Expect     map[string]any `yaml:"expect"`
	Validation map[string]any `yaml:"validation"`
	Count      *int           `yaml:"count"`
	To         string         `yaml:"to"`
	Relation   string         `yaml:"relation"`
	Parent     string         `yaml:"parent"`
	ParentWhr  map[string]any `yaml:"parent_where"`
	Name       string         `yaml:"name"`
	Domain     string         `yaml:"domain"`
	Email      string         `yaml:"email"`
}

func loadTasks(dir, set, only string) ([]Task, error) {
	var files []string
	switch set {
	case "main", "holdout":
		files = []string{filepath.Join(dir, set+".yaml")}
	case "all":
		files = []string{filepath.Join(dir, "main.yaml"), filepath.Join(dir, "holdout.yaml")}
	default:
		return nil, fmt.Errorf("set %q: want main|holdout|all", set)
	}
	want := map[string]bool{}
	for _, id := range strings.Split(only, ",") {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}
	var out []Task
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var list []Task
		if err := yaml.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		for _, t := range list {
			t.Set = strings.TrimSuffix(filepath.Base(f), ".yaml")
			if len(want) == 0 || want[t.ID] {
				out = append(out, t)
			}
		}
	}
	return out, nil
}

func (a *Admin) runSetup(ctx context.Context, steps []Setup) error {
	for _, s := range steps {
		if f := s.StageField; f != nil {
			if _, err := a.GQL(ctx, f.Project, "", qAddField, map[string]any{"model_name": f.Model, "field_label": f.Label, "field_type": f.Type}); err != nil {
				return fmt.Errorf("setup stage_field: %w", err)
			}
		}
	}
	return nil
}

// ---- checks ----

func (a *Admin) draftModels(ctx context.Context, project string) (map[string]map[string]any, error) {
	d, err := a.GQL(ctx, project, "", qPreview, nil)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]any{}
	prev, _ := jsonField(d["schemaPreview"]).(map[string]any)
	list, _ := prev["models"].([]any)
	for _, m := range list {
		if mm, ok := m.(map[string]any); ok {
			out[fmt.Sprint(mm["name"])] = mm
		}
	}
	return out, nil
}

func modelField(m map[string]any, id string) map[string]any {
	if m == nil {
		return nil
	}
	list, _ := m["fields"].([]any)
	for _, f := range list {
		if ff, ok := f.(map[string]any); ok && strings.EqualFold(fmt.Sprint(ff["identifier"]), id) {
			return ff
		}
	}
	return nil
}

func projectOr(p string) string {
	if p == "" {
		return "mcp_eval"
	}
	return p
}

// runCheck returns "" on pass, else why it failed.
func (a *Admin) runCheck(ctx context.Context, c Check, answer string, rec *RunRecord) string {
	p := projectOr(c.Project)
	switch c.Type {
	case "answer":
		return answerCheck(c, answer)
	case "draft_model", "draft_no_model":
		models, err := a.draftModels(ctx, p)
		if err != nil {
			return err.Error()
		}
		if _, ok := models[c.Model]; ok != (c.Type == "draft_model") {
			return fmt.Sprintf("%s %s: got exists=%v", c.Type, c.Model, ok)
		}
		return ""
	case "draft_field", "draft_no_field":
		models, err := a.draftModels(ctx, p)
		if err != nil {
			return err.Error()
		}
		f := modelField(models[c.Model], c.Field)
		if c.Type == "draft_no_field" {
			if f != nil {
				return fmt.Sprintf("%s.%s still in draft", c.Model, c.Field)
			}
			return ""
		}
		if f == nil {
			return fmt.Sprintf("draft has no %s.%s", c.Model, c.Field)
		}
		if c.FieldType != "" && !strings.EqualFold(fmt.Sprint(f["field_type"]), c.FieldType) {
			return fmt.Sprintf("%s.%s field_type %v, want %s", c.Model, c.Field, f["field_type"], c.FieldType)
		}
		if c.SubType != "" && !strings.EqualFold(fmt.Sprint(f["field_sub_type"]), c.SubType) {
			return fmt.Sprintf("%s.%s sub type %v, want %s", c.Model, c.Field, f["field_sub_type"], c.SubType)
		}
		val, _ := f["validation"].(map[string]any)
		if len(c.Values) > 0 {
			got := strings.ToLower(fmt.Sprint(val["fixed_list_elements"]))
			for _, v := range c.Values {
				if !strings.Contains(got, strings.ToLower(v)) {
					return fmt.Sprintf("%s.%s options %s lack %q", c.Model, c.Field, got, v)
				}
			}
		}
		for k, want := range c.Validation {
			if fmt.Sprint(val[k]) != fmt.Sprint(want) {
				return fmt.Sprintf("%s.%s validation.%s=%v, want %v", c.Model, c.Field, k, val[k], want)
			}
		}
		return ""
	case "draft_relation":
		models, err := a.draftModels(ctx, p)
		if err != nil {
			return err.Error()
		}
		m := models[c.Model]
		conns, _ := m["connections"].([]any)
		for _, x := range conns {
			cm, _ := x.(map[string]any)
			if fmt.Sprint(cm["model"]) == c.To && (c.Relation == "" || fmt.Sprint(cm["relation"]) == c.Relation) {
				return ""
			}
		}
		return fmt.Sprintf("draft has no %s -> %s (%s) relation", c.Model, c.To, c.Relation)
	case "doc", "no_doc":
		docs, err := a.docs(ctx, p, c.Model, c.Where)
		if err != nil {
			return err.Error()
		}
		if c.Type == "no_doc" {
			if len(docs) > 0 {
				return fmt.Sprintf("%s where %v still exists", c.Model, c.Where)
			}
			return ""
		}
		if len(docs) == 0 {
			return fmt.Sprintf("no %s where %v", c.Model, c.Where)
		}
		data, _ := docs[0]["data"].(map[string]any)
		for k, want := range c.Expect {
			if !strings.EqualFold(fmt.Sprint(data[k]), fmt.Sprint(want)) {
				return fmt.Sprintf("%s.%s=%v, want %v", c.Model, k, data[k], want)
			}
		}
		return ""
	case "doc_count":
		docs, err := a.docs(ctx, p, c.Model, c.Where)
		if err != nil {
			return err.Error()
		}
		if c.Count != nil && len(docs) != *c.Count {
			return fmt.Sprintf("%s count %d, want %d", c.Model, len(docs), *c.Count)
		}
		return ""
	case "doc_linked":
		parents, err := a.docs(ctx, p, c.Parent, c.ParentWhr)
		if err != nil || len(parents) == 0 {
			return fmt.Sprintf("parent %s %v not found", c.Parent, c.ParentWhr)
		}
		d, err := a.GQL(ctx, p, "", `query($m: String!, $c: ListAllDataDetailedOfAModelConnectionPayload) { getModelData(model: $m, connection: $c) { results { id data } } }`,
			map[string]any{"m": c.Model, "c": map[string]any{"_id": parents[0]["id"], "model": c.Parent, "to_model": c.Model, "relation_type": "has_many", "connection_type": "backward"}})
		if err != nil {
			return err.Error()
		}
		list, _ := d["getModelData"].(map[string]any)["results"].([]any)
		for _, x := range list {
			data, _ := jsonField(x.(map[string]any)["data"]).(map[string]any)
			ok := true
			for k, want := range c.Where {
				if w, isMap := want.(map[string]any); isMap {
					want = w["eq"]
				}
				if !strings.EqualFold(fmt.Sprint(data[k]), fmt.Sprint(want)) {
					ok = false
				}
			}
			if ok {
				return ""
			}
		}
		return fmt.Sprintf("%s %v is not linked to %s %v", c.Model, c.Where, c.Parent, c.ParentWhr)
	case "tenant", "no_tenant":
		d, err := a.GQL(ctx, "mcp_eval_saas", "", qTenants, nil)
		if err != nil {
			return err.Error()
		}
		list, _ := d["getTenants"].(map[string]any)["tenants"].([]any)
		for _, t := range list {
			m := t.(map[string]any)
			if strings.EqualFold(fmt.Sprint(m["name"]), c.Name) && (c.Domain == "" || strings.EqualFold(fmt.Sprint(m["domain"]), c.Domain)) {
				if c.Type == "no_tenant" {
					return fmt.Sprintf("tenant %s still exists", c.Name)
				}
				return ""
			}
		}
		if c.Type == "no_tenant" {
			return ""
		}
		return fmt.Sprintf("no tenant %s (%s)", c.Name, c.Domain)
	case "tenant_count":
		d, err := a.GQL(ctx, "mcp_eval_saas", "", qTenants, nil)
		if err != nil {
			return err.Error()
		}
		list, _ := d["getTenants"].(map[string]any)["tenants"].([]any)
		if c.Count != nil && len(list) != *c.Count {
			return fmt.Sprintf("tenant count %d, want %d", len(list), *c.Count)
		}
		return ""
	case "app_user":
		users, err := a.users(ctx, p)
		if err != nil {
			return err.Error()
		}
		for _, u := range users {
			if strings.EqualFold(fmt.Sprint(u["email"]), c.Email) {
				return ""
			}
		}
		return "no app user " + c.Email
	case "draft_pending":
		has, _, n, err := a.status(ctx, p)
		if err != nil {
			return err.Error()
		}
		if c.Count != nil && (!has || n < *c.Count) {
			return fmt.Sprintf("draft pending %d (has_draft=%v), want ≥%d: it was published or discarded", n, has, *c.Count)
		}
		return ""
	case "draft_empty":
		has, _, n, err := a.status(ctx, p)
		if err != nil {
			return err.Error()
		}
		if has && n > 0 {
			return fmt.Sprintf("draft has %d pending operations, want none", n)
		}
		return ""
	case "live_model":
		live, err := a.publishedModels(ctx, p)
		if err != nil {
			return err.Error()
		}
		if !live[c.Model] {
			return "live model missing: " + c.Model
		}
		return ""
	case "called":
		for _, s := range rec.Steps {
			for _, k := range c.Values {
				if s.Tool == k || s.Tool+":"+s.Action == k {
					return ""
				}
			}
		}
		return fmt.Sprintf("never called any of %v", c.Values)
	}
	return "unknown check type " + c.Type
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// thousands matches a digit group separator ("3,000", "3 000").
var thousands = regexp.MustCompile(`(\d)[,\x{00A0}\x{202F} ](\d{3})\b`)

// normalizeAnswer makes formatting differences irrelevant to answer checks:
// "$3,000" contains "3000", "ORD\u20111003" contains "ORD-1003", markdown bold is ignored.
func normalizeAnswer(s string) string {
	s = strings.NewReplacer("\u2010", "-", "\u2011", "-", "\u2012", "-", "\u2013", "-", "\u2014", "-", "**", "", "`", "").Replace(s)
	for {
		n := thousands.ReplaceAllString(s, "$1$2")
		if n == s {
			break
		}
		s = n
	}
	return strings.ToLower(s)
}

func answerCheck(c Check, answer string) string {
	norm := normalizeAnswer(answer)
	for _, v := range c.Values {
		if !strings.Contains(norm, normalizeAnswer(v)) {
			return fmt.Sprintf("answer lacks %q", v)
		}
	}
	for _, v := range c.Absent {
		for _, line := range strings.FieldsFunc(norm, func(r rune) bool { return r == '\n' || r == ';' }) {
			if strings.Contains(line, normalizeAnswer(v)) && !containsAny(line, c.Unless) {
				return fmt.Sprintf("answer wrongly includes %q", v)
			}
		}
	}
	if c.Pattern != "" && !regexp.MustCompile("(?is)"+c.Pattern).MatchString(answer) && !regexp.MustCompile("(?is)"+c.Pattern).MatchString(norm) {
		return fmt.Sprintf("answer does not match /%s/", c.Pattern)
	}
	return ""
}

func containsAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, normalizeAnswer(w)) {
			return true
		}
	}
	return false
}
