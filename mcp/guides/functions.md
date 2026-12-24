# Functions

Functions are server-side code that runs on the engine.

1. See what exists: `query_functions(action: "list")`.
2. Create or edit: `manage_function(action: "upsert", name, source, description, trigger_type)`;
   set `update: true` when changing an existing function.
3. Test before deploying: `manage_function(action: "test_draft", name, data: {...})`.
4. Deploy: `manage_function(action: "deploy", name)`.
5. Run the deployed version: `manage_function(action: "execute", name, data: {...})`.
6. Something broke: `query_functions(action: "deployments", name)` then
   `manage_function(action: "rollback", name, revision_id, confirm: true)`.

Errors from a run are also in the logs: `query_logs(action: "search", text: "<function name>")`.
