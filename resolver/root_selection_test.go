package resolver

import (
	"testing"

	"github.com/tailor-platform/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
)

func rootSelectionFor(t *testing.T, query string) ast.SelectionSet {
	t.Helper()
	doc, err := parser.ParseQuery(&ast.Source{Input: query})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return doc.Operations[0].SelectionSet
}

func aggregateFieldNames(sel *ast.SelectionSet) []string {
	var out []string
	for _, s := range *sel {
		f := s.(*ast.Field)
		if f.Name != "aggregate" {
			continue
		}
		for _, a := range f.SelectionSet {
			out = append(out, a.(*ast.Field).Name)
		}
	}
	return out
}

// Two aliases of the same model must each get their own aggregate fields
// (the 2026-12-27 dashboard bug: `receivable` got `sales`' fields and summed null).
func TestRootFieldSelection_aliasesOfSameModel(t *testing.T) {
	root := rootSelectionFor(t, `{
		sales: ledgerListCount(where:{transaction_source:{eq:"order"}}) { total aggregate { transaction_amount instant_profit } }
		receivable: ledgerListCount(where:{collectable_due:{gt:0}}) { total aggregate { collectable_due } }
	}`)
	for key, want := range map[string]string{"sales": "transaction_amount", "receivable": "collectable_due"} {
		sel := rootFieldSelection(root, graphql.ResolveInfo{Path: &graphql.ResponsePath{Key: key}}, "ledger")
		if sel == nil {
			t.Fatalf("%s: no selection", key)
		}
		got := aggregateFieldNames(sel)
		if len(got) == 0 || got[0] != want {
			t.Fatalf("%s: aggregate fields %v, want first %q", key, got, want)
		}
	}
}

func TestRootFieldSelection_noAliasAndFallback(t *testing.T) {
	root := rootSelectionFor(t, `{ ledgerListCount { aggregate { giveable_due } } }`)
	sel := rootFieldSelection(root, graphql.ResolveInfo{Path: &graphql.ResponsePath{Key: "ledgerListCount"}}, "ledger")
	if got := aggregateFieldNames(sel); len(got) != 1 || got[0] != "giveable_due" {
		t.Fatalf("by name: %v", got)
	}
	// Unknown key: old behaviour, first field of the model.
	sel = rootFieldSelection(root, graphql.ResolveInfo{}, "ledger")
	if sel == nil {
		t.Fatal("fallback returned nil")
	}
}
