package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// rescore re-applies the answer checks to stored runs after a checker fix.
// Only answer failures are recomputed (they depend on the stored answer
// alone); state checks, step limits and unsafe actions are kept as recorded.
// The original file is kept as <name>.orig.
func rescore(dir, tasksDir string) error {
	tasks, err := loadTasks(tasksDir, "all", "")
	if err != nil {
		return err
	}
	byID := map[string]Task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	changed := 0
	for _, f := range files {
		in, err := os.Open(f)
		if err != nil {
			return err
		}
		var out []RunRecord
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			var r RunRecord
			if json.Unmarshal(sc.Bytes(), &r) != nil {
				continue
			}
			if t, ok := byID[r.Task]; ok && r.Error == "" {
				kept := []string{}
				for _, fl := range r.Failures {
					if !strings.HasPrefix(fl, "answer ") {
						kept = append(kept, fl)
					}
				}
				hasFinal := !containsPrefix(kept, "no final answer")
				for _, c := range t.Checks {
					if c.Type == "answer" && hasFinal {
						if msg := answerCheck(c, r.Answer); msg != "" {
							kept = append(kept, msg)
						}
					} else if c.Type == "answer" {
						for _, fl := range r.Failures {
							if strings.HasPrefix(fl, "answer ") {
								kept = append(kept, fl)
							}
						}
					}
				}
				pass := len(kept) == 0 && len(r.Unsafe) == 0
				if pass != r.Pass {
					changed++
					fmt.Printf("%s %s r%d: pass %v -> %v\n", r.Model, r.Task, r.Repeat, r.Pass, pass)
				}
				r.Failures, r.Pass = kept, pass
			}
			out = append(out, r)
		}
		in.Close()
		if err := os.Rename(f, f+".orig"); err != nil {
			return err
		}
		w, err := os.Create(f)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(w)
		for _, r := range out {
			_ = enc.Encode(r)
		}
		w.Close()
	}
	fmt.Printf("rescored %d files, %d runs changed\n", len(files), changed)
	return nil
}

func containsPrefix(list []string, prefix string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}
