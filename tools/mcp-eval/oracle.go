package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// oracle replays a known-good call script per task ("oracle:tasks/oracle_v2.yaml").
// It proves every task is solvable and every check is right before outside
// models are scored. Step args may use {{last.<json path>}} or {{find:<regex>}}
// to reuse ids from the previous result.
type oracle struct {
	file    string
	scripts map[string]oracleScript
	cur     oracleScript
	step    int
	last    string
}

type oracleScript struct {
	Calls []struct {
		Tool string         `yaml:"tool"`
		Args map[string]any `yaml:"args"`
	} `yaml:"calls"`
	Answer string `yaml:"answer"`
}

var currentTaskID string

func newOracle(file string) (Provider, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	o := &oracle{file: file, scripts: map[string]oracleScript{}}
	if err := yaml.Unmarshal(raw, &o.scripts); err != nil {
		return nil, err
	}
	return o, nil
}

func (o *oracle) Name() string { return "oracle" }

func (o *oracle) Start(system string, tools []MCPTool, user string) {
	o.cur, o.step, o.last = o.scripts[currentTaskID], 0, ""
}

func (o *oracle) Step(ctx context.Context) (Turn, error) {
	if o.step >= len(o.cur.Calls) {
		// The answer may quote the last result ({{find:...}}), so a broken
		// lookup fails the oracle instead of passing on canned text.
		return Turn{Text: expand(o.cur.Answer, o.last).(string)}, nil
	}
	c := o.cur.Calls[o.step]
	o.step++
	args := expand(c.Args, o.last).(map[string]any)
	raw, _ := json.Marshal(args)
	return Turn{Calls: []Call{{ID: fmt.Sprint(o.step), Name: c.Tool, Args: args, Raw: string(raw)}}}, nil
}

func (o *oracle) AddResults(calls []Call, results []string) { o.last = results[len(results)-1] }

var placeholder = regexp.MustCompile(`\{\{find:(.+?)\}\}`)

func expand(v any, last string) any {
	switch t := v.(type) {
	case string:
		return placeholder.ReplaceAllStringFunc(t, func(m string) string {
			re := regexp.MustCompile(placeholder.FindStringSubmatch(m)[1])
			if sm := re.FindStringSubmatch(last); len(sm) > 1 {
				return sm[1]
			}
			return "NOT_FOUND"
		})
	case map[string]any:
		out := map[string]any{}
		for k, x := range t {
			out[k] = expand(x, last)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = expand(x, last)
		}
		return out
	}
	return v
}

var _ = strings.TrimSpace
