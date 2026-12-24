# mcp-eval

Measures how well outside LLMs (Gemini, Grok, DeepSeek/Qwen via OpenRouter,
small models) use the Apito remote MCP with nothing but the tool list and the
server instructions. Claude runs the harness; it is never a scored model.

## How it works
- A sandbox engine (its own data dir, port 5077, backups off) holds two
  projects: `mcp_eval` (general) and `mcp_eval_saas` (SaaS). The harness
  refuses every other project.
- `seed` publishes the fixture schema (customer, order with a has_one relation,
  ticket) and `reset` restores documents, tenants, app users and functions and
  discards drafts. Every task run starts from `reset`.
- Each run exchanges the sandbox `apt_` token for a fresh MCP token and opens a
  new MCP session, so the model starts cold.
- System prompt = a generic client preamble + the server `instructions`.
  No docs, no web.
- Checks are deterministic reads of engine state through the admin (console)
  session, never through the MCP under test. No LLM judge.
- Every run also fails if the live schema changed: the MCP never publishes,
  so a change means a staged edit leaked to live (engine bug).

## Secrets (macOS Keychain, never logged)
| service | what |
|---|---|
| `apito-eval-sandbox` | sandbox console password for `eval@sandbox.local` |
| `apito-eval-apt` | sandbox `apt_` token (preset `mcp_advanced`, both eval projects) |
| `apito-eval-gemini` | Google AI Studio key |
| `apito-eval-xai` | xAI key |
| `apito-eval-openrouter` | OpenRouter key (DeepSeek, Qwen) |

## Commands
```sh
mcp-eval seed                       # fixtures (idempotent)
mcp-eval models                     # tool-capable models per configured provider
mcp-eval run -models oracle:tasks/oracle_v2.yaml -label oracle -set all   # proves tasks + checks
mcp-eval run -models gemini:<id>,xai:<id>,openrouter:<id> -label v2 -repeats 3
mcp-eval run -set holdout ...       # only after tuning is done
mcp-eval report -out runs           # REPORT.md scorecard
```

Task files: `tasks/main.yaml` (tuning), `tasks/holdout.yaml` (never read while
tuning), `tasks/oracle_v2.yaml` (known-good call scripts).

## Baseline (v1)
`engine-v1` is built from open-core `8f26395` (the shipped 112-tool surface)
with one change for fairness: token exchange grants write, so v1 is scored on
its tools rather than on its read-only exchange grant.
