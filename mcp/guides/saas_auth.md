# App users and sign-in

App users are the people who sign in to the app built on Apito (customers, staff).
They are not Console team members (those are `query_access(action: "team")`).

- Find: `query_app_users(action: "search", q: "rahim")`
- Create: `manage_app_user(action: "create", email | phone, password, role)`; roles come
  from `query_access(action: "roles")`. In SaaS projects pass `tenant_id` (or select it with use_project).
- Change: `manage_app_user(action: "update", user_id, ...)`; new password: `reset_password`.
- Test a sign-in: `manage_app_user(action: "login", email | phone, password)` returns a user token.
- Sign-in options (email, phone, Google, default role): `query_settings(action: "auth")`,
  change with `manage_settings(action: "update_auth", input: {...})`.
