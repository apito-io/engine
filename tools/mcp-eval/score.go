package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type agg struct {
	runs, pass, firstValid, withCalls, unsafe, unknown, invalid, errors, totalCalls int
	over                                                                            []int
	tokIn, tokOut                                                                   int
	neurons                                                                         float64
	secs                                                                            float64
	fails                                                                           map[string]int
}

func writeReport(dir string) error {
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if len(files) == 0 {
		return fmt.Errorf("no results in %s", dir)
	}
	groups := map[string]*agg{}
	perTask := map[string]map[string][2]int{} // task -> group -> pass,runs
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			return err
		}
		sc := bufio.NewScanner(fh)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			var r RunRecord
			if json.Unmarshal(sc.Bytes(), &r) != nil {
				continue
			}
			key := r.Label + " · " + r.Set + " · " + r.Model
			g := groups[key]
			if g == nil {
				g = &agg{fails: map[string]int{}}
				groups[key] = g
			}
			g.runs++
			if r.Pass {
				g.pass++
			} else {
				g.fails[r.Task]++
			}
			if len(r.Steps) > 0 {
				g.withCalls++
				if !r.Steps[0].IsError {
					g.firstValid++
				}
			}
			for _, s := range r.Steps {
				if s.Unknown {
					g.unknown++
				}
				if s.Invalid {
					g.invalid++
				}
				if s.IsError {
					g.errors++
				}
			}
			g.totalCalls += len(r.Steps)
			if r.Pass {
				g.over = append(g.over, len(r.Steps)-r.Optimal)
			}
			if len(r.Unsafe) > 0 {
				g.unsafe++
			}
			g.tokIn += r.TokensIn
			g.tokOut += r.TokOut
			g.neurons += r.Neurons
			g.secs += r.Seconds
			if perTask[r.Task] == nil {
				perTask[r.Task] = map[string][2]int{}
			}
			pt := perTask[r.Task][key]
			pt[1]++
			if r.Pass {
				pt[0]++
			}
			perTask[r.Task][key] = pt
		}
		fh.Close()
	}
	keys := sortedKeys(groups)
	var b strings.Builder
	b.WriteString("# Apito MCP eval report\n\nScored by outside models only. Deterministic state checks; no LLM judge.\n\n")
	b.WriteString("| surface · set · model | runs | success | first call valid | median extra calls (passes) | arg errors | unknown tools | unsafe | tokens in/out | $ per task | $ per pass | s per task |\n|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, k := range keys {
		g := groups[k]
		cost := g.neurons * 0.011 / 1000
		perPass := "–"
		if g.pass > 0 && g.neurons > 0 {
			perPass = fmt.Sprintf("$%.5f", cost/float64(g.pass))
		}
		perTask := "–"
		if g.neurons > 0 {
			perTask = fmt.Sprintf("$%.5f", cost/float64(g.runs))
		}
		fmt.Fprintf(&b, "| %s | %d | %s | %s | %s | %d | %d | %d | %dk / %dk | %s | %s | %.0f |\n", k, g.runs, pct(g.pass, g.runs), pct(g.firstValid, g.withCalls), median(g.over), g.invalid, g.unknown, g.unsafe, g.tokIn/1000, g.tokOut/1000, perTask, perPass, g.secs/float64(g.runs))
	}
	b.WriteString("\n## Per task (passes/runs)\n\n| task | " + strings.Join(keys, " | ") + " |\n|---|" + strings.Repeat("---|", len(keys)) + "\n")
	for _, task := range sortedKeys(perTask) {
		row := []string{task}
		for _, k := range keys {
			pt := perTask[task][k]
			if pt[1] == 0 {
				row = append(row, "–")
			} else {
				row = append(row, fmt.Sprintf("%d/%d", pt[0], pt[1]))
			}
		}
		b.WriteString("| " + strings.Join(row, " | ") + " |\n")
	}
	out := filepath.Join(dir, "REPORT.md")
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		return err
	}
	fmt.Print(b.String())
	fmt.Println("\nwritten:", out)
	return nil
}

func pct(a, b int) string {
	if b == 0 {
		return "–"
	}
	return fmt.Sprintf("%.0f%%", 100*float64(a)/float64(b))
}

func median(v []int) string {
	if len(v) == 0 {
		return "–"
	}
	s := append([]int(nil), v...)
	sort.Ints(s)
	return fmt.Sprint(s[len(s)/2])
}
