package schemadraft

import (
	"testing"

	"github.com/apito-io/engine/models"
)

// Callers that send only field_type (API, MCP, LLMs) must still get a field
// whose published column DDL is valid.
func TestAddFieldDerivesMissingInputType(t *testing.T) {
	live := &models.ProjectSchema{Models: []*models.ModelType{{Name: "customer"}}}
	cases := map[string]string{"text": "string", "number": "int", "boolean": "bool", "date": "string", "object": "object"}
	for fieldType, want := range cases {
		draft, err := ReplayOperations(live, []*Operation{{
			ID: "1", Type: "add_field", ModelName: "customer",
			Payload: map[string]interface{}{"model_name": "customer", "field_label": "F " + fieldType, "field_type": fieldType, "validation": map[string]interface{}{"required": true}},
		}})
		if err != nil {
			t.Fatalf("%s: %v", fieldType, err)
		}
		if got := draft.Models[0].Fields[0].InputType; got != want {
			t.Errorf("%s: input_type %q, want %q", fieldType, got, want)
		}
	}
	draft, err := ReplayOperations(live, []*Operation{{
		ID: "1", Type: "add_field", ModelName: "customer",
		Payload: map[string]interface{}{"model_name": "customer", "field_label": "Price", "field_type": "number", "input_type": "double"},
	}})
	if err != nil || draft.Models[0].Fields[0].InputType != "double" {
		t.Fatalf("explicit input_type must win: %v %+v", err, draft.Models[0].Fields[0])
	}
}
