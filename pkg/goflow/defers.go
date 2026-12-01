package goflow

import (
	"go/ast"

	"github.com/phoban01/generative-architecture/pkg/expr"
)

// A deferred function literal runs at every exit that follows it (ADR-0015):
// defer func() { if err := scope.Close(); err != nil && reterr == nil {
// reterr = err } }(). Typed extraction lowers a return under one or more
// defers as the assignment of the method's named error result to the
// return's error value, then the deferred bodies, last deferred first, then
// the return of the named result. A method without a named error result
// runs the deferred bodies before the return as it stands. A defer of any
// other shape, and a return inside a deferred body, are diagnostics.

// deferStatement registers defer func() { ... }() for the statements that
// follow it in the block (see block). It adds no node and reports false for
// any other statement.
func (e *extractor) deferStatement(s ast.Stmt, next int) (int, bool, error) {
	d, ok := s.(*ast.DeferStmt)
	if !ok {
		return 0, false, nil
	}
	lit, ok := ast.Unparen(d.Call.Fun).(*ast.FuncLit)
	if !ok || len(d.Call.Args) != 0 || d.Call.Ellipsis.IsValid() {
		return 0, true, e.diagnose(s, "defer", "only defer func() { ... }() is modelled")
	}
	if lit.Type.Params != nil && len(lit.Type.Params.List) > 0 || lit.Type.Results != nil && len(lit.Type.Results.List) > 0 {
		return 0, true, e.diagnose(s, "defer", "a deferred function literal takes no parameters and returns nothing")
	}
	if e.inDefer {
		return 0, true, e.diagnose(s, "defer", "a defer inside a deferred body is not modelled")
	}
	return next, true, nil
}

// activeDefers returns the deferred literals of stmts declared before
// index i, after outer.
func activeDefers(outer []*ast.FuncLit, stmts []ast.Stmt, i int) []*ast.FuncLit {
	out := outer
	for _, s := range stmts[:i] {
		d, ok := s.(*ast.DeferStmt)
		if !ok {
			continue
		}
		if lit, ok := ast.Unparen(d.Call.Fun).(*ast.FuncLit); ok {
			out = append(out[:len(out):len(out)], lit)
		}
	}
	return out
}

// deferredReturn lowers the return node ret under the defers in force.
func (e *extractor) deferredReturn(ret Node, s ast.Stmt) (int, error) {
	if e.inDefer {
		return 0, e.diagnose(s, "defer", "a return inside a deferred body is not modelled")
	}
	errorValue := ret.ReturnError
	if e.namedError != "" && len(ret.Results) > 1 {
		ret.ReturnError = expr.Expression(e.namedError)
		ret.Results[len(ret.Results)-1] = expr.Expression(e.namedError)
	}
	next := e.add(ret, s, -1, 0)
	e.inDefer = true
	defers := e.defers
	e.defers = nil
	defer func() { e.inDefer, e.defers = false, defers }()
	for i := len(defers) - 1; i >= 0; i-- {
		id, err := e.block(defers[i].Body.List, next)
		if err != nil {
			return 0, err
		}
		next = id
	}
	if e.namedError != "" && len(ret.Results) > 1 {
		return e.add(Node{Kind: "assign", Updates: map[string]expr.Expression{e.namedError: errorValue}}, s, next, 0), nil
	}
	return next, nil
}
