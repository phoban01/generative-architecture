package goflow

import (
	"go/ast"
	"go/token"
)

// objectName returns the object local an expression names: an identifier,
// its address, or an aliased selection such as a scope's
// clusterScope.AWSCluster, which Options.Aliases maps to the local it holds
// (ADR-0015). It reports false for any other expression.
func (e *extractor) objectName(x ast.Expr) (string, bool) {
	x = ast.Unparen(x)
	if u, ok := x.(*ast.UnaryExpr); ok && u.Op == token.AND {
		x = ast.Unparen(u.X)
	}
	switch v := x.(type) {
	case *ast.Ident:
		return v.Name, v.Name != "_"
	case *ast.SelectorExpr:
		local, ok := e.opts.Aliases[Code(v)]
		return local, ok
	}
	return "", false
}
