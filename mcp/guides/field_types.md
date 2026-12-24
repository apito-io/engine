# Field types

Use `manage_field(action: "add", model, field_label, field_type, ...)`.

| field_type | Stores | Extra params |
|---|---|---|
| text | short string | `validation.required`, `validation.unique` |
| multiline | long text / rich text | |
| number | number | `input_type: "int"` or `"double"` |
| boolean | true/false | |
| date | date/time | |
| media | uploaded file(s) | |
| list | array of values | `field_sub_type: "dynamicList"` |
| geo | latitude/longitude | |
| object | nested group of fields | add children with `parent_field` |
| repeated | list of nested objects | add children with `parent_field` |

## Common recipes
- Dropdown (one choice):
  `{"action": "add", "model": "order", "field_label": "Status", "field_type": "text", "field_sub_type": "dropdown", "validation": {"fixed_list_elements": ["new", "paid", "shipped"]}}`
- Multi choice:
  `{"action": "add", "model": "post", "field_label": "Tags", "field_type": "text", "field_sub_type": "dropdown", "validation": {"fixed_list_elements": ["news", "tips"], "is_multi_choice": true}}`
- Required unique code:
  `{"action": "add", "model": "product", "field_label": "SKU", "field_type": "text", "validation": {"required": true, "unique": true}}`
- Nested address: add `field_label: "Address", field_type: "object"`, then
  `{"action": "add", "model": "customer", "field_label": "City", "field_type": "text", "parent_field": "address", "is_object_field": true}`

## Validation keys
`required`, `unique`, `fixed_list_elements`, `is_multi_choice`, `fixed_list_element_type`,
`as_title` (use as the document title), `placeholder`, `hide`, `is_email`, `is_url`, `is_gallery`, `locals`.

## Names
The identifier is the label in snake_case ("Unit Price" → `unit_price`). Reserved, do not add:
`id`, `_id`, `status` (document publish status), anything starting with `sys_`, or starting with a digit.

Links between models are relations, not fields: see the `relations` guide.
