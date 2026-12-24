package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// Turn is one model step: optional text plus tool calls.
type Turn struct {
	Text  string
	Calls []Call
	Usage Usage
}

type Call struct {
	ID   string
	Name string
	Args map[string]any
	Raw  string // arguments as the model sent them (for made-up-JSON detection)
}

type Usage struct {
	In, Out, Cached int
	Neurons         float64 // Workers AI billing unit ($0.011 per 1000)
}

// Provider runs a chat with tools. History is kept inside the provider in
// its own wire format, so model-specific fields (Gemini thought signatures,
// OpenAI tool_call ids) round-trip untouched.
type Provider interface {
	Name() string
	Start(system string, tools []MCPTool, user string)
	Step(ctx context.Context) (Turn, error)
	AddResults(calls []Call, results []string)
}

func newProvider(spec string) (Provider, error) {
	kind, model, ok := strings.Cut(spec, ":")
	if !ok {
		return nil, fmt.Errorf("model %q: want provider:model (gemini:…, xai:…, openrouter:…)", spec)
	}
	switch kind {
	case "oracle":
		return newOracle(model)
	case "workers":
		return newWorkers(model)
	case "gemini":
		key, err := keychain("apito-eval-gemini")
		if err != nil {
			return nil, err
		}
		return &gemini{model: model, key: key}, nil
	case "xai":
		key, err := keychain("apito-eval-xai")
		if err != nil {
			return nil, err
		}
		return &openaiCompat{label: spec, base: "https://api.x.ai/v1", model: model, key: key}, nil
	case "openrouter":
		key, err := keychain("apito-eval-openrouter")
		if err != nil {
			return nil, err
		}
		return &openaiCompat{label: spec, base: "https://openrouter.ai/api/v1", model: model, key: key}, nil
	}
	return nil, fmt.Errorf("unknown provider %q", kind)
}

var httpLLM = &http.Client{Timeout: 240 * time.Second}

func postJSON(ctx context.Context, url string, headers map[string]string, body any, out any) error {
	raw, _ := json.Marshal(body)
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := httpLLM.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(2<<attempt) * time.Second)
			continue
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(data), 300))
			time.Sleep(time.Duration(5<<attempt) * time.Second)
			continue
		}
		if resp.StatusCode >= 400 {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(data), 600))
		}
		return json.Unmarshal(data, out)
	}
	return lastErr
}

// ---- OpenAI-compatible (xAI Grok, OpenRouter: DeepSeek, Qwen, …) ----

type openaiCompat struct {
	label, base, model, key string
	tools                   []map[string]any
	msgs                    []map[string]any
}

func (p *openaiCompat) Name() string { return p.label }

func (p *openaiCompat) Start(system string, tools []MCPTool, user string) {
	p.tools = nil
	for _, t := range tools {
		p.tools = append(p.tools, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": t.InputSchema,
		}})
	}
	p.msgs = []map[string]any{{"role": "system", "content": system}, {"role": "user", "content": user}}
}

func (p *openaiCompat) Step(ctx context.Context) (Turn, error) {
	var out struct {
		Choices []struct {
			Message map[string]any `json:"message"`
		} `json:"choices"`
		Usage struct {
			Prompt     int     `json:"prompt_tokens"`
			Completion int     `json:"completion_tokens"`
			Neurons    float64 `json:"neurons"`
			Details    struct {
				Cached int `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	body := map[string]any{"model": p.model, "messages": p.msgs, "tools": p.tools, "tool_choice": "auto", "max_tokens": 4096}
	if err := postJSON(ctx, p.base+"/chat/completions", map[string]string{"Authorization": "Bearer " + p.key}, body, &out); err != nil {
		return Turn{}, err
	}
	if len(out.Choices) == 0 {
		return Turn{}, fmt.Errorf("no choices")
	}
	msg := out.Choices[0].Message
	if os.Getenv("MCP_EVAL_DEBUG") != "" {
		raw, _ := json.Marshal(msg)
		fmt.Fprintln(os.Stderr, "DEBUG", p.label, truncate(string(raw), 800))
	}
	content := msg["content"]
	if content == nil {
		content = "" // Workers AI rejects assistant messages with null content
	}
	keep := map[string]any{"role": "assistant", "content": content}
	turn := Turn{Usage: Usage{In: out.Usage.Prompt, Out: out.Usage.Completion, Cached: out.Usage.Details.Cached, Neurons: out.Usage.Neurons}}
	turn.Text, _ = msg["content"].(string)
	if tcs, ok := msg["tool_calls"].([]any); ok && len(tcs) > 0 {
		keep["tool_calls"] = tcs
		for _, tc := range tcs {
			m, _ := tc.(map[string]any)
			fn, _ := m["function"].(map[string]any)
			raw, _ := fn["arguments"].(string)
			args := map[string]any{}
			_ = json.Unmarshal([]byte(raw), &args)
			turn.Calls = append(turn.Calls, Call{ID: fmt.Sprint(m["id"]), Name: fmt.Sprint(fn["name"]), Args: args, Raw: raw})
		}
	}
	if rc, ok := msg["reasoning_content"]; ok && rc != nil {
		keep["reasoning_content"] = rc // DeepSeek reasoning models want it back
	}
	p.msgs = append(p.msgs, keep)
	return turn, nil
}

func (p *openaiCompat) AddResults(calls []Call, results []string) {
	for i, c := range calls {
		p.msgs = append(p.msgs, map[string]any{"role": "tool", "tool_call_id": c.ID, "content": results[i]})
	}
}

// ---- Google Gemini (native function calling, as Gemini CLI uses it) ----

type gemini struct {
	model, key string
	system     string
	tools      []map[string]any
	contents   []map[string]any
}

func (g *gemini) Name() string { return "gemini:" + g.model }

func (g *gemini) Start(system string, tools []MCPTool, user string) {
	g.system = system
	decls := []map[string]any{}
	for _, t := range tools {
		decls = append(decls, map[string]any{"name": t.Name, "description": t.Description, "parametersJsonSchema": t.InputSchema})
	}
	g.tools = []map[string]any{{"functionDeclarations": decls}}
	g.contents = []map[string]any{{"role": "user", "parts": []any{map[string]any{"text": user}}}}
}

func (g *gemini) Step(ctx context.Context) (Turn, error) {
	var out struct {
		Candidates []struct {
			Content map[string]any `json:"content"`
		} `json:"candidates"`
		Usage struct {
			In  int `json:"promptTokenCount"`
			Out int `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
	}
	body := map[string]any{
		"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": g.system}}},
		"contents":          g.contents,
		"tools":             g.tools,
	}
	url := "https://generativelanguage.googleapis.com/v1beta/models/" + g.model + ":generateContent"
	if err := postJSON(ctx, url, map[string]string{"x-goog-api-key": g.key}, body, &out); err != nil {
		return Turn{}, err
	}
	if len(out.Candidates) == 0 || out.Candidates[0].Content == nil {
		return Turn{}, fmt.Errorf("no candidate (blocked or empty)")
	}
	content := out.Candidates[0].Content
	if content["role"] == nil {
		content["role"] = "model"
	}
	g.contents = append(g.contents, content) // verbatim: keeps thoughtSignature
	turn := Turn{Usage: Usage{In: out.Usage.In, Out: out.Usage.Out}}
	parts, _ := content["parts"].([]any)
	for i, part := range parts {
		m, _ := part.(map[string]any)
		if t, ok := m["text"].(string); ok && m["thought"] != true {
			turn.Text += t
		}
		if fc, ok := m["functionCall"].(map[string]any); ok {
			args, _ := fc["args"].(map[string]any)
			raw, _ := json.Marshal(args)
			turn.Calls = append(turn.Calls, Call{ID: fmt.Sprint(i), Name: fmt.Sprint(fc["name"]), Args: args, Raw: string(raw)})
		}
	}
	return turn, nil
}

func (g *gemini) AddResults(calls []Call, results []string) {
	parts := []any{}
	for i, c := range calls {
		parts = append(parts, map[string]any{"functionResponse": map[string]any{"name": c.Name, "response": map[string]any{"result": results[i]}}})
	}
	g.contents = append(g.contents, map[string]any{"role": "user", "parts": parts})
}

// listModels prints the tool-capable models each configured provider offers,
// so model ids are picked from what exists today rather than guessed.
func listModels(ctx context.Context) {
	listWorkersModels(ctx)
	if key, err := keychain("apito-eval-gemini"); err == nil {
		var out struct {
			Models []struct {
				Name    string   `json:"name"`
				Methods []string `json:"supportedGenerationMethods"`
			} `json:"models"`
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://generativelanguage.googleapis.com/v1beta/models?pageSize=200", nil)
		req.Header.Set("x-goog-api-key", key)
		if resp, err := httpLLM.Do(req); err == nil {
			_ = json.NewDecoder(resp.Body).Decode(&out)
			resp.Body.Close()
		}
		for _, m := range out.Models {
			if strings.Contains(strings.Join(m.Methods, ","), "generateContent") && strings.Contains(m.Name, "gemini") {
				fmt.Println("gemini:" + strings.TrimPrefix(m.Name, "models/"))
			}
		}
	} else {
		fmt.Println("# gemini:", err)
	}
	for _, p := range []struct{ kind, url, svc string }{{"xai", "https://api.x.ai/v1/models", "apito-eval-xai"}, {"openrouter", "https://openrouter.ai/api/v1/models", "apito-eval-openrouter"}} {
		key, err := keychain(p.svc)
		if err != nil {
			fmt.Printf("# %s: %v\n", p.kind, err)
			continue
		}
		var out struct {
			Data []struct {
				ID         string   `json:"id"`
				Parameters []string `json:"supported_parameters"`
			} `json:"data"`
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		if resp, err := httpLLM.Do(req); err == nil {
			_ = json.NewDecoder(resp.Body).Decode(&out)
			resp.Body.Close()
		}
		ids := []string{}
		for _, m := range out.Data {
			if p.kind == "openrouter" {
				id := strings.ToLower(m.ID)
				tools := strings.Contains(strings.Join(m.Parameters, ","), "tools")
				if !tools || !(strings.HasPrefix(id, "deepseek/") || strings.HasPrefix(id, "qwen/")) {
					continue
				}
			}
			ids = append(ids, p.kind+":"+m.ID)
		}
		sort.Strings(ids)
		for _, id := range ids {
			fmt.Println(id)
		}
	}
}
