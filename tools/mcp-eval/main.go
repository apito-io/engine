// Command mcp-eval measures how well outside LLMs use the Apito remote MCP.
// It drives real models (Gemini, Grok, DeepSeek/Qwen via OpenRouter) against
// a sandbox engine, checks the resulting state with deterministic checks and
// writes a scorecard. Claude only runs the harness; it is never a scored model.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	base := fs.String("base", "http://localhost:5077", "sandbox engine base URL")
	models := fs.String("models", "", "comma list provider:model (run); empty = defaults")
	tasksDir := fs.String("tasks", "tasks", "task directory")
	set := fs.String("set", "main", "task set: main | holdout | all")
	only := fs.String("only", "", "comma list of task ids")
	repeats := fs.Int("repeats", 1, "runs per task per model")
	label := fs.String("label", "v2", "surface label for the report (v1 | v2)")
	out := fs.String("out", "runs", "output directory")
	project := fs.String("project", "mcp_eval", "gql: eval project id")
	query := fs.String("q", "", "gql: GraphQL document")
	vars := fs.String("vars", "", "gql: JSON variables")
	_ = fs.Parse(args)
	ctx := context.Background()

	switch cmd {
	case "seed", "reset":
		admin := must(NewAdmin(ctx, *base))
		start := time.Now()
		if cmd == "seed" {
			check(admin.Seed(ctx))
		} else {
			check(admin.Reset(ctx))
		}
		fmt.Printf("%s ok (%s)\n", cmd, time.Since(start).Round(time.Millisecond))
	case "inspect":
		admin := must(NewAdmin(ctx, *base))
		d := must(admin.GQL(ctx, "mcp_eval", "", qPreview, nil))
		b, _ := json.MarshalIndent(jsonField(d["schemaPreview"]), "", "  ")
		fmt.Println(string(b))
		docs := must(admin.docs(ctx, "mcp_eval", "order", nil))
		b, _ = json.MarshalIndent(docs, "", "  ")
		fmt.Println(string(b))
	case "gql":
		admin := must(NewAdmin(ctx, *base))
		var v map[string]any
		if *vars != "" {
			check(json.Unmarshal([]byte(*vars), &v))
		}
		d, err := admin.GQL(ctx, *project, "", *query, v)
		if err != nil {
			fmt.Println("error:", err)
		}
		b, _ := json.MarshalIndent(d, "", "  ")
		fmt.Println(string(b))
	case "models":
		listModels(ctx)
	case "run":
		check(runAll(ctx, RunConfig{Base: *base, Models: *models, TasksDir: *tasksDir, Set: *set, Only: *only, Repeats: *repeats, Label: *label, Out: *out}))
	case "rescore":
		check(rescore(*out, *tasksDir))
	case "report":
		check(writeReport(*out))
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: mcp-eval seed|reset|inspect|gql|models|run|rescore|report [flags]")
	os.Exit(2)
}

func must[T any](v T, err error) T {
	check(err)
	return v
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
