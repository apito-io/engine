package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os/exec"
	"strings"
	"time"
)

// Admin talks to the sandbox engine as the console does (cookie session),
// never through the MCP under test. It seeds fixtures, resets state between
// runs and checks results.
type Admin struct {
	Base string
	HTTP *http.Client
}

// Sandbox projects the harness may touch. Anything else is refused.
var allowedProjects = map[string]bool{"mcp_eval": true, "mcp_eval_saas": true}

func keychain(service string) (string, error) {
	out, err := exec.Command("security", "find-generic-password", "-s", service, "-w").Output()
	if err != nil {
		return "", fmt.Errorf("keychain %s: not found (store it with: security add-generic-password -U -a eval -s %s -w <value>)", service, service)
	}
	return strings.TrimSpace(string(out)), nil
}

func NewAdmin(ctx context.Context, base string) (*Admin, error) {
	jar, _ := cookiejar.New(nil)
	a := &Admin{Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Jar: jar, Timeout: 120 * time.Second}}
	pw, err := keychain("apito-eval-sandbox")
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{"email": "eval@sandbox.local", "secret": pw})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, a.Base+"/auth/v2/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("sandbox login: HTTP %d", resp.StatusCode)
	}
	return a, nil
}

// GQL runs system GraphQL for one sandbox project and returns data.
func (a *Admin) GQL(ctx context.Context, project, tenant, query string, vars map[string]any) (map[string]any, error) {
	if !allowedProjects[project] {
		return nil, fmt.Errorf("refusing project %q: the eval only touches sandbox projects", project)
	}
	body, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, a.Base+"/system/graphql", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Apito-Project-Id", project)
	if tenant != "" {
		req.Header.Set("X-Apito-Tenant-ID", tenant)
	}
	resp, err := a.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var env struct {
		Data   map[string]any `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("graphql: HTTP %d %s", resp.StatusCode, truncate(string(raw), 200))
	}
	if len(env.Errors) > 0 {
		return env.Data, fmt.Errorf("graphql: %s", env.Errors[0].Message)
	}
	return env.Data, nil
}

// jsonField decodes a field that the engine returns as a JSON string.
func jsonField(v any) any {
	if s, ok := v.(string); ok {
		var out any
		if json.Unmarshal([]byte(s), &out) == nil {
			return out
		}
	}
	return v
}
