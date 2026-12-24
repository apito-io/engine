package mcp

// Surface is the remote MCP tool list (v2): 25 task-shaped tools. Naming rule:
// query_* tools only read, manage_* tools change data. Every manage_* change to
// the schema is staged as a draft; publishing happens in the Console.
func Surface() []ToolSpec { return surface }

var surface = []ToolSpec{
	{
		Name: "list_projects", Title: "List projects", Kind: KindRead, Idempotent: true,
		Description: "List the Apito projects this connection can use (id, name, type). Call this first, then use_project with the id. " +
			"Returns [{id, name, description, project_type}]. Example: {}",
		Actions: []ActionSpec{{Name: "", Op: "list_projects", Example: map[string]any{}}},
	},
	{
		Name: "use_project", Title: "Select project", Kind: KindScope, Idempotent: true,
		Description: "Select the project (and, for SaaS projects, optionally a tenant) that every other tool works on for this session. " +
			"Call it once after list_projects; call again to switch. Returns the project and its model names. Example: {\"project_id\": \"p_123\"}",
		Actions: []ActionSpec{{Name: "", Local: "use_project",
			Params: []Param{
				{Name: "project_id", Type: "string", Required: true, Description: "Project id from list_projects."},
				{Name: "tenant_id", Type: "string", Description: "Optional SaaS tenant id (query_tenants) for tenant data tools."},
			},
			Example: map[string]any{"project_id": "p_123"}}},
	},
	{
		Name: "get_context", Title: "Current context", Kind: KindRead, Idempotent: true,
		Description: "Show the selected project and tenant, whether this connection may write, the edition, the Console link, and the pending schema draft. " +
			"Use when unsure what is selected or why a call was refused. Example: {}",
		Actions: []ActionSpec{{Name: "", Local: "get_context", Example: map[string]any{}}},
	},
	{
		Name: "get_guide", Title: "Read a guide", Kind: KindRead, Idempotent: true,
		Description: "Read a short how-to for one topic before a multi-step task (e.g. relation changes, SaaS tenants). " +
			"Returns markdown with the exact tool calls to make. Example: {\"topic\": \"relations\"}",
		Actions: []ActionSpec{{Name: "", Local: "get_guide",
			Params:  []Param{{Name: "topic", Type: "string", Required: true, Enum: guideTopics(), Description: "Guide to read."}},
			Example: map[string]any{"topic": "schema_changes"}}},
	},
	{
		Name: "query_schema", Title: "Read the schema", Kind: KindRead, Idempotent: true,
		Description: "Read models, fields and relations of the selected project. list_models = model names; get_model = fields of one model (or all); " +
			"preview_draft = schema including unpublished draft changes; effective = live + draft; relation_graph = all relations with cardinality; " +
			"document_counts / physical_health / model_health = data and table checks; public_model_map = public GraphQL names. " +
			"For draft history use query_schema_history. Example: {\"action\": \"get_model\", \"model\": \"product\"}",
		Actions: []ActionSpec{
			{Name: "list_models", Op: "list_models", Summary: "Model names.", Example: map[string]any{"action": "list_models"}},
			{Name: "get_model", Op: "get_model_schema", Summary: "Fields of a model; omit model for all.", Example: map[string]any{"action": "get_model", "model": "product"}},
			{Name: "preview_draft", Op: "get_schema_preview", Summary: "The schema with your staged changes applied (what publishing would produce). source: effective (default), draft, live or version.",
				Params: []Param{{Name: "source", Default: "effective", Enum: []string{"effective", "draft", "live", "version"}, Description: "effective = draft if one exists, else live (default); draft = only the staged draft; live = published schema; version = a past version (needs version)."}}},
			{Name: "effective", Op: "get_effective_schema", Summary: "Live schema with the draft applied."},
			{Name: "relation_graph", Op: "get_relation_graph", Summary: "Every relation and its cardinality."},
			{Name: "document_counts", Op: "get_model_document_counts", Summary: "Documents per model."},
			{Name: "physical_health", Op: "get_project_physical_health", Summary: "Do database tables match the schema."},
			{Name: "model_health", Op: "get_model_physical_health", Summary: "Table check for one model."},
			{Name: "public_model_map", Op: "get_public_graphql_model_map", Summary: "Public GraphQL names of the models."},
		},
	},
	{
		Name: "query_schema_history", Title: "Schema draft & history", Kind: KindRead, Idempotent: true,
		Description: "Read the schema draft and published versions. status = is there a draft and how many changes; change_plan / draft_summary = the staged operations and their state; " +
			"diff = draft vs live; versions = published history; events = draft timeline. Example: {\"action\": \"status\"}",
		Actions: []ActionSpec{
			{Name: "status", Op: "get_schema_versioning_status", Summary: "Draft present, changeset id, pending changes.", Example: map[string]any{"action": "status"}},
			{Name: "change_plan", Op: "get_schema_change_plan", Summary: "Staged operations with status."},
			{Name: "draft_summary", Op: "summarize_schema_draft_for_review", Summary: "Short list of staged operations."},
			{Name: "diff", Op: "get_schema_diff", Summary: "Draft vs live.", ProOnly: true},
			{Name: "versions", Op: "list_schema_versions", Summary: "Published versions.", ProOnly: true},
			{Name: "events", Op: "list_schema_change_events", Summary: "Draft timeline.", ProOnly: true},
		},
	},
	{
		Name: "manage_model", Title: "Change models", Kind: KindWrite,
		Description: "Create, change, rename or delete a model in the schema draft, and manage unique keys. Changes are staged; the user publishes them in the Console. " +
			"Fields are changed with manage_field, relations with manage_relation. delete needs confirm: true and acknowledge_permanent_deletion: true. " +
			"Example: {\"action\": \"create\", \"model\": \"product\"}",
		Actions: []ActionSpec{
			{Name: "create", Op: "create_model", Summary: "New model.", Example: map[string]any{"action": "create", "model": "product"}},
			{Name: "update", Op: "update_model", Summary: "Change single-record or common-model flags."},
			{Name: "rename", Op: "rename_model", Summary: "Rename a model.", Params: []Param{{Name: "new_name", Required: true}}},
			{Name: "delete", Op: "delete_model", Summary: "Delete a model and its data (permanent after publish)."},
			{Name: "set_unique_key", Op: "upsert_unique_key", Summary: "Create or replace a unique key over columns.", Example: map[string]any{"action": "set_unique_key", "model": "product", "name": "sku_unique", "columns": []string{"sku"}}},
			{Name: "delete_unique_key", Op: "delete_unique_key", Summary: "Remove a unique key."},
			{Name: "reconcile_common", Op: "reconcile_common_models", Summary: "SaaS: re-sync common models to tenants."},
		},
	},
	{
		Name: "manage_field", Title: "Change fields", Kind: KindWrite,
		Description: "Add, change, rename, delete or reorder a field of a model in the schema draft. add needs model, field_label and field_type. " +
			"For a dropdown use field_type text, field_sub_type dropdown and validation.fixed_list_elements. delete needs confirm: true. " +
			"Example: {\"action\": \"add\", \"model\": \"product\", \"field_label\": \"Price\", \"field_type\": \"number\", \"input_type\": \"double\"}",
		Actions: []ActionSpec{
			{Name: "add", Op: "add_field", Summary: "New field.", Params: []Param{{Name: "field_type", Required: true}},
				Example: map[string]any{"action": "add", "model": "product", "field_label": "Price", "field_type": "number", "input_type": "double"}},
			{Name: "update", Op: "update_field", Summary: "Change type, validation or description of the field named by field_label."},
			{Name: "rename", Op: "rename_field", Summary: "Rename a field.", Params: []Param{{Name: "new_name", Required: true}}},
			{Name: "delete", Op: "delete_field", Summary: "Delete a field."},
			{Name: "reorder", Op: "reorder_fields", Summary: "Move a field.", Params: []Param{{Name: "move_type", Default: "reorder"}}},
		},
	},
	{
		Name: "manage_relation", Title: "Change relations", Kind: KindWrite,
		Description: "Add or delete a relation between two models, or change its cardinality. add needs from_model, to_model, forward_connection_type and reverse_connection_type (has_one/has_many). " +
			"To change an existing relation's cardinality: preview_transition first, then migrate with the returned plan_hash. delete needs confirm: true. " +
			"Example: {\"action\": \"add\", \"from_model\": \"order\", \"to_model\": \"customer\", \"forward_connection_type\": \"has_one\", \"reverse_connection_type\": \"has_many\"}",
		Actions: []ActionSpec{
			{Name: "add", Op: "add_relation", Summary: "New relation.",
				Example: map[string]any{"action": "add", "from_model": "order", "to_model": "customer", "forward_connection_type": "has_one", "reverse_connection_type": "has_many"}},
			{Name: "delete", Op: "delete_relation", Summary: "Remove a relation."},
			{Name: "preview_transition", Op: "preview_relation_transition", Summary: "Check a cardinality change; returns plan_hash."},
			{Name: "migrate", Op: "migrate_relation", Summary: "Stage the cardinality change from preview_transition."},
		},
	},
	{
		Name: "manage_schema_draft", Title: "Discard schema draft", Kind: KindWrite,
		Description: "Throw away every unpublished schema change (the whole draft). Needs confirm: true. Publishing is not possible here; the user publishes in the Console. " +
			"Example: {\"action\": \"discard\", \"confirm\": true}",
		Actions: []ActionSpec{
			{Name: "discard", Op: "discard_schema_draft", Summary: "Discard the draft; changeset_id defaults to the current draft.",
				Params: []Param{{Name: "changeset_id", Description: "Draft to discard; omit for the current draft."}}},
		},
	},
	{
		Name: "query_data", Title: "Read documents", Kind: KindRead, Idempotent: true,
		Description: "Read documents (rows) of a model. list = paged documents with optional search and where filter; get = one document by id; " +
			"related = documents linked to one document through a relation (e.g. the customer of an order, the orders of a customer; relation links are not in data, so use this instead of guessing filters); " +
			"revisions = history of a document; probe_public = what the public API returns for a document. To change documents use manage_data. " +
			"Example: {\"action\": \"list\", \"model\": \"product\", \"limit\": 10}",
		Actions: []ActionSpec{
			{Name: "list", Op: "list_data", Summary: "Paged documents.", Example: map[string]any{"action": "list", "model": "product", "limit": 10}},
			{Name: "get", Op: "get_data", Summary: "One document.", Params: []Param{{Name: "id", Description: "Document id (results[].id from query_data list)."}}, Example: map[string]any{"action": "get", "model": "product", "id": "abc123"}},
			{Name: "related", Local: "related_data", Summary: "Documents linked to one document through a relation.",
				Params: []Param{
					{Name: "model", Type: "string", Required: true, Description: "Model of the document you start from (e.g. order)."},
					{Name: "id", Type: "string", Required: true, Description: "Id of that document (results[].id from query_data list)."},
					{Name: "related", Type: "string", Required: true, Description: "Related model to list (e.g. customer). query_schema(action: get_model) shows each model's connections."},
					{Name: "known_as", Type: "string", Description: "Relation name; only needed when two relations link the same models."},
					{Name: "where", Type: "object", Description: "Optional filter on the related documents, same shape as list."},
					{Name: "limit", Type: "integer", Description: "Page size (default 20)."},
					{Name: "page", Type: "integer", Description: "Page number from 1."},
				},
				Example: map[string]any{"action": "related", "model": "order", "id": "abc123", "related": "customer"}},
			{Name: "revisions", Op: "list_document_revisions", Summary: "Document history.", Params: []Param{{Name: "id", Description: "Document id."}}},
			{Name: "probe_public", Op: "probe_public_document", Summary: "Public API view of a document.", Params: []Param{{Name: "id", Description: "Document id."}}},
		},
	},
	{
		Name: "manage_data", Title: "Change documents", Kind: KindWrite,
		Description: "Create, update, delete, duplicate documents, or connect/disconnect related documents. upsert without id creates; with id updates. delete needs confirm: true. " +
			"Read the model's fields with query_schema(action: get_model) first. Example: {\"action\": \"upsert\", \"model\": \"product\", \"data\": {\"name\": \"Pen\"}}",
		Actions: []ActionSpec{
			{Name: "upsert", Op: "upsert_data", Summary: "Create (no id) or update (id).", Params: []Param{{Name: "data", Required: true}, {Name: "id", Description: "Document id to update; omit to create."}, {Name: "status", Description: "Publish status of the document: published or draft."}},
				Example: map[string]any{"action": "upsert", "model": "product", "data": map[string]any{"name": "Pen"}}},
			{Name: "delete", Op: "delete_data", Summary: "Delete a document.", Params: []Param{{Name: "id", Required: true, Description: "Document id."}}},
			{Name: "duplicate", Op: "duplicate_data", Summary: "Copy a document.", Params: []Param{{Name: "id", Required: true, Description: "Document id."}}},
			{Name: "connect", Op: "connect_relation", Summary: "Link related documents.", Params: []Param{{Name: "id", Required: true}, {Name: "connect", Required: true}}},
			{Name: "disconnect", Op: "disconnect_relation", Summary: "Unlink related documents.", Params: []Param{{Name: "id", Required: true}, {Name: "disconnect", Required: true}}},
		},
	},
	{
		Name: "query_tenants", Title: "Find tenants", Kind: KindRead, Idempotent: true, ProOnly: true,
		Description: "SaaS projects: list or search tenants (shops/organisations), or find one by domain. Returns tenant ids for use_project(tenant_id) and manage_tenant. " +
			"Example: {\"action\": \"search\", \"q\": \"acme\"}",
		Actions: []ActionSpec{
			{Name: "list", Op: "list_tenants", Summary: "All tenants."},
			{Name: "search", Op: "search_tenants", Summary: "Search by text or status.", Params: []Param{{Name: "status", Description: "Tenant status filter, e.g. active or deleted."}}, Example: map[string]any{"action": "search", "q": "acme"}},
			{Name: "by_domain", Op: "search_tenant_by_domain", Summary: "Tenant for a domain."},
		},
	},
	{
		Name: "manage_tenant", Title: "Change tenants", Kind: KindWrite, ProOnly: true,
		Description: "SaaS projects: create, update, delete or restore a tenant, or issue a tenant token. delete needs confirm: true. " +
			"Example: {\"action\": \"create\", \"name\": \"Acme\", \"domain\": \"acme.example.com\"}",
		Actions: []ActionSpec{
			{Name: "create", Op: "create_tenant", Summary: "New tenant.", Example: map[string]any{"action": "create", "name": "Acme"}},
			{Name: "update", Op: "update_tenant", Summary: "Change a tenant.", Params: []Param{{Name: "tenant_id", Required: true}}},
			{Name: "delete", Op: "delete_tenant", Summary: "Delete a tenant.", Params: []Param{{Name: "tenant_id", Required: true}}},
			{Name: "restore", Op: "restore_tenant", Summary: "Restore a deleted tenant.", Params: []Param{{Name: "tenant_id", Required: true}}},
			{Name: "generate_token", Op: "generate_tenant_token", Summary: "Token scoped to a tenant.", Params: []Param{{Name: "tenant_id", Required: true}}},
		},
	},
	{
		Name: "query_app_users", Title: "Find app users", Kind: KindRead, Idempotent: true,
		Description: "Search the project's app users (end users who sign in to the app, not Console team members). Example: {\"action\": \"search\", \"q\": \"rahim\"}",
		Actions: []ActionSpec{
			{Name: "search", Op: "search_app_users", Summary: "Search users.", Example: map[string]any{"action": "search", "q": "rahim"}},
		},
	},
	{
		Name: "manage_app_user", Title: "Change app users", Kind: KindWrite,
		Description: "Create, update or delete an app user, reset a password, or sign a user in (returns a user token). delete needs confirm: true. " +
			"Example: {\"action\": \"create\", \"email\": \"a@b.com\", \"password\": \"Secret123\", \"role\": \"customer\"}",
		Actions: []ActionSpec{
			{Name: "create", Op: "create_app_user", Summary: "New app user.", Example: map[string]any{"action": "create", "email": "a@b.com", "password": "Secret123"}},
			{Name: "update", Op: "update_app_user", Summary: "Change an app user."},
			{Name: "delete", Op: "delete_app_user", Summary: "Delete an app user."},
			{Name: "reset_password", Op: "reset_app_user_password", Summary: "Set a new password."},
			{Name: "login", Op: "login_app_user", Summary: "Sign in with email/phone + password."},
			{Name: "google_oauth_state", Op: "google_oauth_state", Summary: "Start Google sign-in."},
			{Name: "login_google", Op: "login_app_user_google", Summary: "Finish Google sign-in."},
		},
	},
	{
		Name: "query_access", Title: "Read access control", Kind: KindRead, Idempotent: true,
		Description: "Read roles, the permission catalog, subscription plans, API keys and Console team members. Example: {\"action\": \"roles\"}",
		Actions: []ActionSpec{
			{Name: "roles", Op: "list_roles", Summary: "Roles and their permissions.", Example: map[string]any{"action": "roles"}},
			{Name: "permissions_catalog", Op: "get_permissions_catalog", Summary: "Every permission that can be granted."},
			{Name: "plans", Op: "list_plans", Summary: "Subscription plans."},
			{Name: "api_keys", Op: "list_api_keys", Summary: "API keys (prefix only)."},
			{Name: "team", Op: "list_team_members", Summary: "Console team members."},
		},
	},
	{
		Name: "manage_access", Title: "Change access control", Kind: KindWrite,
		Description: "Create or change roles and plans, create or revoke API keys, and invite Console team members. delete_* needs confirm: true. " +
			"Example: {\"action\": \"upsert_role\", \"name\": \"editor\", \"api_permissions\": {\"product\": [\"read\", \"update\"]}}",
		Actions: []ActionSpec{
			{Name: "upsert_role", Op: "upsert_role", Summary: "Create or update a role.", Example: map[string]any{"action": "upsert_role", "name": "editor"}},
			{Name: "duplicate_role", Op: "duplicate_role", Summary: "Copy a role."},
			{Name: "delete_role", Op: "delete_role", Summary: "Delete a role."},
			{Name: "upsert_plan", Op: "upsert_plan", Summary: "Create or update a plan.", Params: []Param{{Name: "id", Description: "Plan id (new id to create, existing id to update)."}}},
			{Name: "delete_plan", Op: "delete_plan", Summary: "Delete a plan.", Params: []Param{{Name: "id", Description: "Plan id from query_access(action: plans)."}}},
			{Name: "create_api_key", Op: "create_api_key", Summary: "New API key (shown once)."},
			{Name: "delete_api_key", Op: "delete_api_key", Summary: "Revoke an API key."},
			{Name: "invite_member", Op: "update_team_members", Summary: "Invite a Console team member."},
		},
	},
	{
		Name: "query_settings", Title: "Read settings", Kind: KindRead, Idempotent: true,
		Description: "Read project settings: project (name, description), client_runtime (needs platform), auth (sign-in options), storage. Example: {\"action\": \"auth\"}",
		Actions: []ActionSpec{
			{Name: "project", Op: "get_project_settings", Summary: "Name and description.", Example: map[string]any{"action": "project"}},
			{Name: "client_runtime", Op: "get_client_runtime", Summary: "Client runtime for a platform."},
			{Name: "auth", Op: "get_auth_settings", Summary: "Sign-in settings."},
			{Name: "storage", Op: "get_storage_settings", Summary: "File storage settings."},
		},
	},
	{
		Name: "manage_settings", Title: "Change settings", Kind: KindWrite,
		Description: "Change project, client runtime, auth or storage settings. Read the current values with query_settings first and send only what changes. " +
			"Example: {\"action\": \"update_project\", \"description\": \"Shop backend\"}",
		Actions: []ActionSpec{
			{Name: "update_project", Op: "update_project_settings", Summary: "Name, description.", Example: map[string]any{"action": "update_project", "description": "Shop backend"}},
			{Name: "update_client_runtime", Op: "update_client_runtime", Summary: "Client runtime."},
			{Name: "update_auth", Op: "update_auth_settings", Summary: "Sign-in settings."},
			{Name: "update_storage", Op: "update_storage_settings", Summary: "Storage settings."},
		},
	},
	{
		Name: "query_integrations", Title: "Read integrations", Kind: KindRead, Idempotent: true,
		Description: "List webhooks, plugins and uploaded media files. Example: {\"action\": \"webhooks\"}",
		Actions: []ActionSpec{
			{Name: "webhooks", Op: "list_webhooks", Summary: "Webhooks.", Example: map[string]any{"action": "webhooks"}},
			{Name: "plugins", Op: "list_plugins", Summary: "Plugins."},
			{Name: "media", Op: "list_media", Summary: "Uploaded files.", Params: []Param{{Name: "limit", Type: "integer", Description: paramDocs["limit"]}}},
		},
	},
	{
		Name: "manage_integration", Title: "Change integrations", Kind: KindWrite,
		Description: "Create or delete webhooks, configure or remove plugins, delete media files. delete_*/remove_plugin need confirm: true. " +
			"Example: {\"action\": \"create_webhook\", \"name\": \"orders\", \"model\": \"order\", \"events\": [\"create\"], \"url\": \"https://example.com/hook\"}",
		Actions: []ActionSpec{
			{Name: "create_webhook", Op: "create_webhook", Summary: "New webhook.",
				Example: map[string]any{"action": "create_webhook", "name": "orders", "model": "order", "events": []string{"create"}, "url": "https://example.com/hook"}},
			{Name: "delete_webhook", Op: "delete_webhook", Summary: "Delete a webhook.", Params: []Param{{Name: "id", Description: "Webhook id from query_integrations(action: webhooks)."}}},
			{Name: "configure_plugin", Op: "configure_plugin", Summary: "Enable or disable a plugin.", Params: []Param{{Name: "id", Description: "Plugin id from query_integrations(action: plugins)."}}},
			{Name: "remove_plugin", Op: "remove_plugin", Summary: "Remove a plugin.", Params: []Param{{Name: "id", Description: "Plugin id from query_integrations(action: plugins)."}}},
			{Name: "delete_media", Op: "delete_media", Summary: "Delete media files.",
				Params: []Param{{Name: "ids", Type: "array", Items: "string", Required: true, Description: "Media ids from query_integrations(action: media)."}}},
		},
	},
	{
		Name: "query_functions", Title: "Read functions", Kind: KindRead, Idempotent: true,
		Description: "List serverless functions, their revisions and deployments. Example: {\"action\": \"list\"}",
		Actions: []ActionSpec{
			{Name: "list", Op: "list_functions", Summary: "Functions.", Example: map[string]any{"action": "list"}},
			{Name: "revisions", Op: "list_function_revisions", Summary: "Revisions of a function.", Params: []Param{{Name: "name", Description: "Function name from query_functions(action: list)."}}},
			{Name: "deployments", Op: "list_function_deployments", Summary: "Deployments of a function.", Params: []Param{{Name: "name", Description: "Function name from query_functions(action: list)."}}},
		},
	},
	{
		Name: "manage_function", Title: "Change & run functions", Kind: KindWrite,
		Description: "Create or update a function, test a draft, deploy, roll back, delete, or execute a deployed function. Typical flow: upsert → test_draft → deploy. " +
			"delete/rollback need confirm: true. Example: {\"action\": \"test_draft\", \"name\": \"hello\", \"data\": {\"x\": 1}}",
		Actions: []ActionSpec{
			{Name: "upsert", Op: "upsert_function", Summary: "Create or update source.", Params: []Param{{Name: "name", Description: "Function name."}, {Name: "source", Description: "Function source code."}}},
			{Name: "test_draft", Op: "test_function_draft", Summary: "Run the draft with input data.", Params: []Param{{Name: "name", Description: "Function name."}, {Name: "source", Description: "Optional source to test instead of the saved draft."}, {Name: "data", Description: "Input passed to the function."}}, Example: map[string]any{"action": "test_draft", "name": "hello", "data": map[string]any{"x": 1}}},
			{Name: "deploy", Op: "deploy_function", Summary: "Deploy the draft.", Params: []Param{{Name: "name", Description: "Function name."}, {Name: "source", Description: "Optional source to deploy; omit to deploy the saved draft."}}},
			{Name: "rollback", Op: "rollback_function", Summary: "Roll back to a revision.", Params: []Param{{Name: "name", Description: "Function name."}}},
			{Name: "delete", Op: "delete_function", Summary: "Delete a function."},
			{Name: "execute", Op: "execute_function", Summary: "Run the deployed function.",
				Params: []Param{
					{Name: "name", Type: "string", Required: true, Description: "Function name."},
					{Name: "data", GQLVar: "payload", Type: "object", Description: "Input passed to the function."},
				}},
		},
	},
	{
		Name: "query_logs", Title: "Read system logs", Kind: KindRead, Idempotent: true, ProOnly: true,
		Description: "Search engine logs (requests, errors, queries), read one entry or a whole trace, summarize, or check the log store. " +
			"Example: {\"action\": \"search\", \"text\": \"error\", \"limit\": 20}",
		Actions: []ActionSpec{
			{Name: "search", Op: "search_system_logs", Summary: "Search logs.", Example: map[string]any{"action": "search", "text": "error", "limit": 20}},
			{Name: "get", Op: "get_system_log", Summary: "One log entry.", Params: []Param{{Name: "id", Description: "Log entry id from query_logs(action: search)."}}},
			{Name: "trace", Op: "get_system_trace", Summary: "Every entry of a trace."},
			{Name: "summarize", Op: "summarize_system_logs", Summary: "Counts by kind and status."},
			{Name: "health", Op: "get_log_store_health", Summary: "Log store status."},
		},
	},
}

// legacyTools maps the removed per-operation tool names to their replacement,
// so an old prompt gets a precise hint instead of a bare "unknown tool".
func legacyReplacement(name string) (string, bool) {
	if name == "prepare_project_scope" || name == "confirm_project_scope" || name == "get_project_scope" {
		return "use_project(project_id) — scopes are set once per session now", true
	}
	if name == "publish_schema" {
		return "nothing: publishing happens in the Console (see get_context for the link)", true
	}
	if name == "inspect_access_token" || name == "get_project_context" {
		return "get_context()", true
	}
	if _, ok := guides()[name]; ok {
		return "get_guide(topic)", true
	}
	for _, t := range surface {
		for _, a := range t.Actions {
			if a.Op == name {
				if a.Name == "" {
					return t.Name + "()", true
				}
				return t.Name + "(action: \"" + a.Name + "\")", true
			}
		}
	}
	return "", false
}
