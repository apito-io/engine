# Logs

`query_logs` reads the engine's request, error and query logs for the selected project.

- Recent errors: `query_logs(action: "search", text: "error", limit: 20)`
- One entry in full: `query_logs(action: "get", id: "<log id>")`
- Everything that happened in one request: `query_logs(action: "trace", trace_id: "<trace id>")`
- Overview by kind and status: `query_logs(action: "summarize")`
- Is logging healthy: `query_logs(action: "health")`

Search text matches messages, paths, GraphQL operation names and error text.
