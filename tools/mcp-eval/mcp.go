package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MCPClient speaks Streamable HTTP JSON-RPC to the Apito remote MCP, the way
// a desktop client does: initialize, tools/list, tools/call, one session id.
type MCPClient struct {
	Base, Token, Session string
	HTTP                 *http.Client
	nextID               int
}

type MCPTool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

type ToolResult struct {
	Text     string
	IsError  bool
	Protocol bool // JSON-RPC error (not a tool result)
}

// Exchange trades an apt_ access token for an MCP access token, so the run
// needs no browser approval.
func Exchange(base, apt string) (string, error) {
	form := url.Values{
		"grant_type":    {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token": {apt},
		"resource":      {strings.TrimRight(base, "/") + "/mcp"},
	}
	resp, err := http.PostForm(strings.TrimRight(base, "/")+"/oauth/token", form)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("token exchange failed: %s", out.Error)
	}
	return out.AccessToken, nil
}

func NewMCP(base, token string) *MCPClient {
	return &MCPClient{Base: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Timeout: 120 * time.Second}}
}

func (c *MCPClient) rpc(ctx context.Context, method string, params any) (json.RawMessage, *rpcErr, error) {
	c.nextID++
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.nextID, "method": method, "params": params})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+"/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	if c.Session != "" {
		req.Header.Set("Mcp-Session-Id", c.Session)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
		c.Session = s
	}
	raw, _ := io.ReadAll(resp.Body)
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		raw = lastSSEData(raw)
	}
	if resp.StatusCode >= 400 {
		return nil, nil, fmt.Errorf("mcp %s: HTTP %d: %s", method, resp.StatusCode, truncate(string(raw), 300))
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcErr         `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, nil, fmt.Errorf("mcp %s: bad JSON: %v", method, err)
	}
	return env.Result, env.Error, nil
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func lastSSEData(raw []byte) []byte {
	var last []byte
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		if line := sc.Text(); strings.HasPrefix(line, "data:") {
			last = []byte(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	return last
}

// Initialize returns the server instructions (what a client injects as the
// system prompt).
func (c *MCPClient) Initialize(ctx context.Context) (string, error) {
	res, rerr, err := c.rpc(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "apito-mcp-eval", "version": "1"},
	})
	if err != nil {
		return "", err
	}
	if rerr != nil {
		return "", fmt.Errorf("initialize: %s", rerr.Message)
	}
	var out struct {
		Instructions string `json:"instructions"`
	}
	_ = json.Unmarshal(res, &out)
	_, _, _ = c.rpc(ctx, "notifications/initialized", map[string]any{})
	return out.Instructions, nil
}

func (c *MCPClient) ListTools(ctx context.Context) ([]MCPTool, error) {
	res, rerr, err := c.rpc(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	if rerr != nil {
		return nil, fmt.Errorf("tools/list: %s", rerr.Message)
	}
	var out struct {
		Tools []MCPTool `json:"tools"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return nil, err
	}
	return out.Tools, nil
}

func (c *MCPClient) Call(ctx context.Context, name string, args map[string]any) (ToolResult, error) {
	if args == nil {
		args = map[string]any{}
	}
	res, rerr, err := c.rpc(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return ToolResult{}, err
	}
	if rerr != nil {
		return ToolResult{Text: "Error: " + rerr.Message, IsError: true, Protocol: true}, nil
	}
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return ToolResult{}, err
	}
	var parts []string
	for _, p := range out.Content {
		if p.Type == "text" {
			parts = append(parts, p.Text)
		}
	}
	return ToolResult{Text: strings.Join(parts, "\n"), IsError: out.IsError}, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
