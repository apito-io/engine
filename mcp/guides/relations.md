# Relations

A relation links two models in both directions. Each direction is `has_one` or `has_many`.

| Meaning | forward_connection_type | reverse_connection_type |
|---|---|---|
| order belongs to one customer; customer has many orders | has_one (order→customer) | has_many (customer→order) |
| user has one profile; profile has one user | has_one | has_one |
| post has many tags; tag has many posts | has_many | has_many |

## Add
`manage_relation(action: "add", from_model: "order", to_model: "customer", forward_connection_type: "has_one", reverse_connection_type: "has_many")`
Use `known_as` only when the same two models need a second relation.

## Change cardinality of an existing relation (two calls)
1. `query_schema(action: "relation_graph")` to read the current cardinality.
2. `manage_relation(action: "preview_transition", from_model, to_model, from_relation, to_relation, target_from_relation, target_to_relation)`
   → returns `plan_hash`, `blocked`, `safety`. If blocked, stop and tell the user why.
3. `manage_relation(action: "migrate", ...same args..., plan_hash, acknowledgement)`;
   send `acknowledgement` exactly as the preview returned it when data could be lost.

## Link documents (data, not schema)
`manage_data(action: "connect", model: "order", id: "<order id>", connect: {"customer_id": "<customer id>"})`
Read the relation key names with `query_schema(action: "get_model")`.
