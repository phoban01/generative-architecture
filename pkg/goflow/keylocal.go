package goflow

import (
	"go/ast"
	"go/types"
)

// objectKeyType is the type of client.ObjectKey and types.NamespacedName.
const objectKeyType = "k8s.io/apimachinery/pkg/types.NamespacedName"

// keyLocal reports whether lhs := rhs defines a key local: a local of type
// types.NamespacedName, bound once to a composite literal, that is not a
// model symbol. The definition adds no node; the call that reads with the
// key resolves the literal (ADR-0014).
func (e *extractor) keyLocal(lhs, rhs ast.Expr) bool {
	id, ok := lhs.(*ast.Ident)
	if !ok || id.Name == "_" {
		return false
	}
	if _, ok := ast.Unparen(rhs).(*ast.CompositeLit); !ok {
		return false
	}
	obj, ok := e.info.Defs[id].(*types.Var)
	if !ok || types.TypeString(types.Unalias(obj.Type()), nil) != objectKeyType {
		return false
	}
	if _, ok := e.opts.Scope[id.Name]; ok {
		return false
	}
	return e.assignments(obj) == 1
}

// KeyLiteral returns the composite literal a key local was defined from in
// body: the one x := types.NamespacedName{...} that defines the variable
// id names. It reports false when id is not such a local.
func KeyLiteral(info *types.Info, body *ast.BlockStmt, id *ast.Ident) (*ast.CompositeLit, bool) {
	obj, ok := info.Uses[id].(*types.Var)
	if !ok || types.TypeString(types.Unalias(obj.Type()), nil) != objectKeyType {
		return nil, false
	}
	var lit *ast.CompositeLit
	defs := 0
	ast.Inspect(body, func(n ast.Node) bool {
		x, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, lhs := range x.Lhs {
			l, ok := ast.Unparen(lhs).(*ast.Ident)
			if !ok || (info.Defs[l] != obj && info.Uses[l] != obj) {
				continue
			}
			defs++
			if i < len(x.Rhs) {
				lit, _ = ast.Unparen(x.Rhs[i]).(*ast.CompositeLit)
			}
		}
		return true
	})
	return lit, lit != nil && defs == 1
}
