package goflow

import (
	"fmt"
	"go/ast"
	"go/types"
)

// A return statement whose one result is a call of a method on the
// reconciler, return r.reconcileNormal(ctx, scope), hands the rest of the
// reconcile to that method. Typed extraction inlines the method's body at
// the return, with its parameters bound to the call's arguments as for a
// closure (closures.go). A return inside the body is a return of the
// extracted method, so the inlined body ends every path as the caller
// would. The method must be declared in the package, on the same receiver
// type, with the results of the extracted method; a recursive tail call is
// a diagnostic.

// tailCall lowers return r.method(args...). It reports false for any other
// return statement.
func (e *extractor) tailCall(x *ast.ReturnStmt, next int) (int, bool, error) {
	if e.info == nil || len(x.Results) != 1 || len(e.opts.Returns) < 2 {
		return 0, false, nil
	}
	call, ok := ast.Unparen(x.Results[0]).(*ast.CallExpr)
	if !ok || call.Ellipsis.IsValid() {
		return 0, false, nil
	}
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return 0, false, nil
	}
	selection, ok := e.info.Selections[sel]
	if !ok || selection.Kind() != types.MethodVal {
		return 0, false, nil
	}
	fn, ok := selection.Obj().(*types.Func)
	if !ok {
		return 0, false, nil
	}
	c, ok := calleeOf(fn, selection.Recv())
	if !ok || e.receiver == nil || !types.Identical(deref(selection.Recv()), e.receiver) {
		return 0, false, nil
	}
	decl := e.methodDecl(fn)
	if decl == nil || decl.Body == nil {
		return 0, true, e.diagnose(call, "return", fmt.Sprintf("tail call to %s, which is not declared in this package", c.String()))
	}
	for _, f := range e.frames {
		if f.decl == decl {
			return 0, true, e.diagnose(call, "return", "recursive tail call to "+c.String())
		}
	}
	results := 0
	if decl.Type.Results != nil {
		for _, f := range decl.Type.Results.List {
			results += max(1, len(f.Names))
		}
	}
	if results != len(e.opts.Returns) {
		return 0, true, e.diagnose(call, "return", fmt.Sprintf("tail call to %s returns %d results; expected %d", c.String(), results, len(e.opts.Returns)))
	}
	frame := inlineFrame{params: map[*types.Var]ast.Expr{}, next: next, call: call, tail: true, decl: decl}
	var names []*ast.Ident
	if decl.Type.Params != nil {
		for _, f := range decl.Type.Params.List {
			if _, variadic := f.Type.(*ast.Ellipsis); variadic {
				return 0, true, e.diagnose(f, "return", "variadic parameters of a tail call are not supported")
			}
			if f.Names == nil {
				return 0, true, e.diagnose(f, "return", "parameters of a tail call must be named")
			}
			names = append(names, f.Names...)
		}
	}
	if len(names) != len(call.Args) {
		return 0, true, e.diagnose(call, "return", fmt.Sprintf("%s takes %d parameters, called with %d arguments", c.String(), len(names), len(call.Args)))
	}
	for i, name := range names {
		param, ok := e.info.Defs[name].(*types.Var)
		if !ok {
			return 0, true, e.diagnose(name, "return", "parameter without type information")
		}
		frame.params[param] = call.Args[i]
	}
	e.frames = append(e.frames, frame)
	defer func() { e.frames = e.frames[:len(e.frames)-1] }()
	id, err := e.block(decl.Body.List, next)
	return id, true, err
}

// methodDecl finds the declaration of fn among the package's files.
func (e *extractor) methodDecl(fn *types.Func) *ast.FuncDecl {
	for _, f := range e.files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && e.info.Defs[fd.Name] == fn {
				return fd
			}
		}
	}
	return nil
}
