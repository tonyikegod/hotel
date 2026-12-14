package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// The staff app's files are compressed ahead of time on the hotel PC only.
// serve() is shared by the VPS and the hotel PC, so it must not do it: on the
// VPS files are prepared when someone asks for them (rule 13).
func TestOnlyHotelPCPreparesStaffFiles(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]int{}
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Prepare" {
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "staffapi" {
					calls[fn.Name.Name]++
				}
			}
			return true
		})
	}
	if calls["runEdge"] != 1 || len(calls) != 1 {
		t.Fatalf("staffapi.Prepare must be called from runEdge only, got %v", calls)
	}
}
