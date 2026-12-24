# How the project's public API looks

Apps read and write data through the project's public GraphQL/REST API, not through this MCP.

- `query_schema(action: "public_model_map")` lists each model's public GraphQL names.
- Public root operations are camelCase (e.g. `products`, `product`, `upsertProduct`).
- Field names inside selections, filters and `connect` keys stay snake_case,
  exactly as `query_schema(action: "get_model")` shows them.
- `query_data(action: "probe_public", model, id)` shows what the public API returns
  for one document, which helps debug permissions and missing fields.
- Access for apps is controlled by roles (`query_access(action: "roles")`) and API keys
  (`query_access(action: "api_keys")`).
