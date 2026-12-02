package goflow

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"github.com/phoban01/generative-architecture/pkg/expr"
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
	// Error locals of the inlined body are summarized errors too.
	e.declareErrorLocals(decl.Body)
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

// inlineMethod lowers a statement that calls a method of the receiver,
// n, err := r.helper(args) or r.helper(args), by inlining the method's body
// as a closure call inlines a literal (closures.go): the parameters bind to
// the arguments and each return assigns the results to the statement's
// locals, which must be model symbols, error locals, object locals or
// discarded. The method must be declared in the package on the same receiver
// type; a recursive call is a diagnostic. It reports false for any other
// statement, so the caller diagnoses the call as unsummarized.
func (e *extractor) inlineMethod(s ast.Stmt, call *ast.CallExpr, next int) (int, bool, error) {
	if e.info == nil || call.Ellipsis.IsValid() {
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
	if !ok || e.receiver == nil || !types.Identical(deref(selection.Recv()), e.receiver) {
		return 0, false, nil
	}
	c, _ := calleeOf(fn, selection.Recv())
	decl := e.methodDecl(fn)
	if decl == nil || decl.Body == nil {
		return 0, false, nil
	}
	for _, f := range e.frames {
		if f.decl == decl {
			return 0, true, e.diagnose(call, "call", "recursive call to "+c.String())
		}
	}
	frame := inlineFrame{params: map[*types.Var]ast.Expr{}, next: next, call: call, decl: decl}
	var names []*ast.Ident
	if decl.Type.Params != nil {
		for _, f := range decl.Type.Params.List {
			if _, variadic := f.Type.(*ast.Ellipsis); variadic {
				return 0, true, e.diagnose(f, "call", "variadic parameters of an inlined method are not supported")
			}
			if f.Names == nil {
				return 0, true, e.diagnose(f, "call", "parameters of an inlined method must be named")
			}
			names = append(names, f.Names...)
		}
	}
	if len(names) != len(call.Args) {
		return 0, true, e.diagnose(call, "call", fmt.Sprintf("%s takes %d parameters, called with %d arguments", c.String(), len(names), len(call.Args)))
	}
	for i, name := range names {
		param, ok := e.info.Defs[name].(*types.Var)
		if !ok {
			return 0, true, e.diagnose(name, "call", "parameter without type information")
		}
		frame.params[param] = call.Args[i]
	}
	if x, ok := s.(*ast.AssignStmt); ok {
		if x.Tok != token.DEFINE && x.Tok != token.ASSIGN {
			return 0, true, e.diagnose(s, "call", "unsupported assignment of an inlined method's results")
		}
		results := 0
		if decl.Type.Results != nil {
			for _, f := range decl.Type.Results.List {
				results += max(1, len(f.Names))
			}
		}
		if len(x.Lhs) != results {
			return 0, true, e.diagnose(s, "call", fmt.Sprintf("%s returns %d results, assigned to %d locals", c.String(), results, len(x.Lhs)))
		}
		for _, lhs := range x.Lhs {
			id, ok := ast.Unparen(lhs).(*ast.Ident)
			if !ok {
				return 0, true, e.diagnose(lhs, "call", "a result of an inlined method must be assigned to a local")
			}
			target := id.Name
			if t, ok := e.opts.Targets[id.Name]; ok {
				target = t
			}
			if id.Name != "_" {
				if _, ok := e.opts.Scope[target]; !ok {
					if e.opts.Objects != nil && e.opts.Objects(id.Name) {
						// An object result is read through its fields; the
						// inlined returns assign nothing to it.
						target = "_"
					} else {
						return 0, true, e.diagnose(lhs, "call", "result local "+id.Name+" of "+c.String()+" is not a model symbol; declare it in the abstraction or the statement outside")
					}
				}
			}
			frame.targets = append(frame.targets, target)
		}
	}
	// Error locals of the inlined body are summarized errors too.
	e.declareErrorLocals(decl.Body)
	e.frames = append(e.frames, frame)
	defer func() { e.frames = e.frames[:len(e.frames)-1] }()
	id, err := e.block(decl.Body.List, next)
	return id, true, err
}

// declareErrorLocals registers the error locals an inlined body assigns, as
// declareErrors does for the extracted method.
func (e *extractor) declareErrorLocals(body *ast.BlockStmt) {
	ast.Inspect(body, func(n ast.Node) bool {
		x, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for _, lhs := range x.Lhs {
			id, ok := lhs.(*ast.Ident)
			if !ok || id.Name == "_" {
				continue
			}
			if obj := e.info.ObjectOf(id); obj != nil && isErrorType(obj.Type()) {
				e.opts.Errors[id.Name] = true
				if _, ok := e.opts.Scope[id.Name]; !ok {
					e.opts.Scope[id.Name] = expr.Symbol{Type: "bool", Quint: id.Name}
				}
			}
		}
		return true
	})
}

// receiverBodies returns the body of the extracted method and of every other
// method of its receiver type declared in the package: the methods that may
// inline into it, whose statements a declaration may name.
func (e *extractor) receiverBodies() []*ast.BlockStmt {
	bodies := []*ast.BlockStmt{e.method}
	if e.receiver == nil {
		return bodies
	}
	for _, f := range e.files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) != 1 || fd.Body == nil || fd.Body == e.method {
				continue
			}
			if t := e.info.TypeOf(fd.Recv.List[0].Type); t != nil && types.Identical(deref(t), e.receiver) {
				bodies = append(bodies, fd.Body)
			}
		}
	}
	return bodies
}
