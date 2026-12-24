# SaaS projects: tenants and models

In a SaaS project every tenant (shop, organisation) has its own data.

- Tenants are managed with `query_tenants` / `manage_tenant`, never with `manage_data`.
- To read or write one tenant's documents, select it: `use_project(project_id, tenant_id)`.
  Without a tenant, data tools work on the shared/common level only.
- **Common models** (`is_common_model: true`) hold data shared by every tenant
  (e.g. a product catalogue). Normal models are per tenant.
- Changing `is_common_model` on an existing model moves data; set
  `common_model_migration` and ask the user first.
- After schema changes to common models are published, `manage_model(action: "reconcile_common")`
  re-syncs them to all tenants if the Console reports a mismatch.

Find a tenant: `query_tenants(action: "search", q: "acme")` or
`query_tenants(action: "by_domain", domain: "acme.example.com")`.
