package goflow

import (
	"fmt"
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

// aliasAssign reports whether x := scope.Field binds a local to an aliased
// selection. The definition adds no node when the local has the name of
// the local the alias maps to; another name needs its own alias, so it is a
// diagnostic.
func (e *extractor) aliasAssign(x *ast.AssignStmt) (bool, error) {
	if x.Tok != token.DEFINE || len(x.Lhs) != 1 || len(x.Rhs) != 1 {
		return false, nil
	}
	sel, ok := ast.Unparen(x.Rhs[0]).(*ast.SelectorExpr)
	if !ok {
		return false, nil
	}
	target, ok := e.opts.Aliases[Code(sel)]
	if !ok {
		return false, nil
	}
	id, ok := x.Lhs[0].(*ast.Ident)
	if !ok || id.Name != target {
		return true, e.diagnose(x, "alias", fmt.Sprintf("%s binds the aliased %s to another name; name the local %s or declare the alias %s", Code(x), Code(sel), target, Code(x.Lhs[0])))
	}
	return true, nil
}
