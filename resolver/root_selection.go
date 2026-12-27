package resolver

import (
	"github.com/tailor-platform/graphql"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/apito-io/engine/utility"
)

// rootFieldSelection returns the selection set of the root field being resolved.
//
// One request may ask for the same model several times under different aliases
// (`sales: ledgerListCount(...) { aggregate { a } }  due: ledgerListCount(...) { aggregate { b } }`).
// Each alias must get its own fields, so the field is found by its response key
// (alias, or name when there is none). Matching on the model name alone would hand
// every alias the first one's fields. Falls back to that old match when the key is unknown.
func rootFieldSelection(root ast.SelectionSet, info graphql.ResolveInfo, model string) *ast.SelectionSet {
	key := ""
	if info.Path != nil {
		if k, ok := info.Path.Key.(string); ok {
			key = k
		}
	}
	var byModel *ast.SelectionSet
	for _, sel := range root {
		field, ok := sel.(*ast.Field)
		if !ok {
			continue
		}
		responseKey := field.Alias
		if responseKey == "" {
			responseKey = field.Name
		}
		if key != "" && responseKey == key {
			return &field.SelectionSet
		}
		if byModel == nil && utility.SingularResourceName(field.Name) == model {
			byModel = &field.SelectionSet
		}
	}
	return byModel
}
