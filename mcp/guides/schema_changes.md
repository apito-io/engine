# Changing the schema

Schema changes are never applied directly. Every manage_model / manage_field /
manage_relation call adds one operation to the project's **draft**. A person
reviews the draft and publishes it in the Console (Settings → Schema changes).
This MCP cannot publish.

## Steps
1. `list_projects` → `use_project(project_id)`.
2. Look before you change: `query_schema(action: "get_model", model: "product")`.
3. Stage changes, for example:
   - `manage_model(action: "create", model: "product")`
   - `manage_field(action: "add", model: "product", field_label: "Name", field_type: "text", validation: {"required": true})`
   - `manage_field(action: "add", model: "product", field_label: "Price", field_type: "number", input_type: "double")`
4. Check what is staged: `query_schema_history(action: "draft_summary")`.
5. Tell the user to review and publish in the Console (link: `get_context`).

## Rules
- One change per call. If a call fails, read the error: it names the fix.
- "already exists in draft" means that change is already staged; do not repeat it.
- "publish in progress" means wait and retry later; nothing was staged.
- Renames and deletes of things that are already published lose data after publish;
  ask the user before staging them. Deletes need `confirm: true`.
- To undo everything staged: `manage_schema_draft(action: "discard", confirm: true)`.
- Model and field names: model names are lower snake_case (`order_item`); a field's
  identifier is derived from its label ("Unit Price" → `unit_price`).
