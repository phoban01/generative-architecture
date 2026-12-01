package goflow

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"github.com/phoban01/generative-architecture/pkg/expr"
)

// Object metadata idioms (ADR-0014). obj.DeletionTimestamp.IsZero() reads
// the selected metadata.deletionTimestamp field, a string whose zero value
// is the empty string. controllerutil.ContainsFinalizer, AddFinalizer and
// RemoveFinalizer read and write the membership of one finalizer, which the
// abstraction selects as the bool field metadata.finalizers.<name>. An
// error accumulator, a []error local the abstraction declares as a bool,
// says whether any error was appended: len(errs) > 0 reads it and
// kerrors.NewAggregate(errs) returns it.

const (
	aggregatePackage = "k8s.io/apimachinery/pkg/util/errors"
)

// metaIdiom lowers obj.DeletionTimestamp.IsZero() and
// controllerutil.ContainsFinalizer(obj, f) in an expression. AddFinalizer
// and RemoveFinalizer change the object, so as plain values they are a
// diagnostic; finalizerStatement and finalizerBranch read them.
func (e *extractor) metaIdiom(call *ast.CallExpr) (expr.Expression, bool, error) {
	c, ok := e.callee(call)
	if !ok {
		return "", false, nil
	}
	if c.Package == metav1Package && (c.Receiver == "Time" || c.Receiver == "MicroTime") && c.Method == "IsZero" {
		sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok {
			return "", false, nil
		}
		v, err := e.expression(sel.X, "string")
		if err != nil {
			return "", true, err
		}
		return expr.Expression("(" + string(v) + ` == "")`), true, nil
	}
	f, ok, err := e.finalizerCall(call)
	if !ok || err != nil {
		return "", ok, err
	}
	if f.op != "ContainsFinalizer" {
		return "", true, e.diagnose(call, "finalizer", f.op+" changes the object; use it as a statement or as an if condition")
	}
	return f.field, true, nil
}

// finalizerUse is one controllerutil finalizer call: the operation and the
// membership field of the finalizer on the object.
type finalizerUse struct {
	op    string
	field expr.Expression
}

// finalizerCall matches controllerutil.ContainsFinalizer, AddFinalizer or
// RemoveFinalizer on an object local with a constant finalizer.
func (e *extractor) finalizerCall(call *ast.CallExpr) (finalizerUse, bool, error) {
	c, ok := e.callee(call)
	if !ok || c.Package != controllerutilPackage || c.Receiver != "" {
		return finalizerUse{}, false, nil
	}
	switch c.Method {
	case "ContainsFinalizer", "AddFinalizer", "RemoveFinalizer":
	default:
		return finalizerUse{}, false, nil
	}
	if len(call.Args) != 2 || call.Ellipsis.IsValid() || e.opts.Field == nil {
		return finalizerUse{}, true, e.diagnose(call, "finalizer", c.Method+" takes an object and one finalizer")
	}
	key, ok := e.constantKey(call.Args[1])
	if !ok {
		return finalizerUse{}, true, e.diagnose(call.Args[1], "finalizer", "the finalizer must be a constant string")
	}
	obj := ast.Unparen(call.Args[0])
	if u, ok := obj.(*ast.UnaryExpr); ok && u.Op == token.AND {
		obj = ast.Unparen(u.X)
	}
	root, ok := obj.(*ast.Ident)
	if !ok {
		return finalizerUse{}, true, e.diagnose(call.Args[0], "finalizer", "the object must be a local")
	}
	field, ok := e.opts.Field(root.Name, []string{"metadata", "finalizers", key})
	if !ok {
		return finalizerUse{}, true, e.diagnose(call, "field", fmt.Sprintf("unmapped field %s.metadata.finalizers.%s", root.Name, key))
	}
	return finalizerUse{op: c.Method, field: field}, true, nil
}

// finalizerStatement lowers controllerutil.AddFinalizer(obj, f) or
// RemoveFinalizer(obj, f) as a statement: the membership becomes true or
// false. It reports false for any other statement.
func (e *extractor) finalizerStatement(s ast.Stmt, next int) (int, bool, error) {
	x, ok := s.(*ast.ExprStmt)
	if !ok {
		return 0, false, nil
	}
	call, ok := ast.Unparen(x.X).(*ast.CallExpr)
	if !ok {
		return 0, false, nil
	}
	f, ok, err := e.finalizerCall(call)
	if !ok || err != nil {
		return 0, ok, err
	}
	if f.op == "ContainsFinalizer" {
		return 0, true, e.diagnose(s, "finalizer", "ContainsFinalizer as a statement has no effect")
	}
	return e.add(Node{Kind: "assign", Updates: map[string]expr.Expression{string(f.field): expr.Expression(fmt.Sprint(f.op == "AddFinalizer"))}}, s, next, 0), true, nil
}

// finalizerBranch lowers if controllerutil.AddFinalizer(obj, f) { body }:
// a branch on the finalizer's absence whose body starts by setting it. The
// Remove form branches on its presence and clears it. yes is the lowered
// body and next the node after the statement; an else clause or an init
// statement is left to the generic lowering.
func (e *extractor) finalizerBranch(x *ast.IfStmt, yes, next int) (int, bool, error) {
	if x.Init != nil || x.Else != nil {
		return 0, false, nil
	}
	call, ok := ast.Unparen(x.Cond).(*ast.CallExpr)
	if !ok {
		return 0, false, nil
	}
	f, ok, err := e.finalizerCall(call)
	if !ok || err != nil || f.op == "ContainsFinalizer" {
		return 0, ok && err != nil, err
	}
	adding := f.op == "AddFinalizer"
	set := e.add(Node{Kind: "assign", Updates: map[string]expr.Expression{string(f.field): expr.Expression(fmt.Sprint(adding))}}, x.Cond, yes, 0)
	condition := f.field
	if adding {
		condition = "!(" + f.field + ")"
	}
	return e.add(Node{Kind: "branch", Expression: condition}, x.Cond, set, next), true, nil
}

// errorList reports whether x names a []error local the scope declares as
// a bool: an error accumulator.
func (e *extractor) errorList(x ast.Expr) (string, bool) {
	id, ok := ast.Unparen(x).(*ast.Ident)
	if !ok || e.info == nil {
		return "", false
	}
	v, ok := e.info.ObjectOf(id).(*types.Var)
	if !ok {
		return "", false
	}
	slice, ok := types.Unalias(v.Type()).(*types.Slice)
	if !ok {
		return "", false
	}
	if !types.Identical(slice.Elem(), types.Universe.Lookup("error").Type()) {
		return "", false
	}
	s, ok := e.opts.Scope[id.Name]
	return id.Name, ok && s.Type == "bool"
}

// errorListStatement lowers errs := []error{} to false and
// errs = append(errs, v) to errs || v, where v is a summarized error or an
// error constructor. It reports false for any other statement.
func (e *extractor) errorListStatement(s ast.Stmt, next int) (int, bool, error) {
	x, ok := s.(*ast.AssignStmt)
	if !ok || len(x.Lhs) != 1 || len(x.Rhs) != 1 {
		return 0, false, nil
	}
	name, ok := e.errorList(x.Lhs[0])
	if !ok {
		return 0, false, nil
	}
	rhs := ast.Unparen(x.Rhs[0])
	if lit, ok := rhs.(*ast.CompositeLit); ok && x.Tok == token.DEFINE {
		if len(lit.Elts) != 0 {
			return 0, true, e.diagnose(s, "errors", "an error accumulator starts empty")
		}
		return e.add(Node{Kind: "assign", Updates: map[string]expr.Expression{name: "false"}}, s, next, 0), true, nil
	}
	call, ok := rhs.(*ast.CallExpr)
	if !ok || x.Tok != token.ASSIGN {
		return 0, true, e.diagnose(s, "errors", "an error accumulator is only appended to")
	}
	if id, ok := ast.Unparen(call.Fun).(*ast.Ident); !ok || id.Name != "append" || len(call.Args) != 2 || call.Ellipsis.IsValid() {
		return 0, true, e.diagnose(s, "errors", "an error accumulator is only appended to, one error at a time")
	}
	if base, ok := e.errorList(call.Args[0]); !ok || base != name {
		return 0, true, e.diagnose(call.Args[0], "errors", "append must extend the same accumulator")
	}
	v, err := e.errorValue(call.Args[1])
	if err != nil {
		return 0, true, err
	}
	return e.add(Node{Kind: "assign", Updates: map[string]expr.Expression{name: expr.Expression("(" + name + " || " + string(v) + ")")}}, s, next, 0), true, nil
}

// errorValue lowers an error-typed expression to whether it is present: a
// summarized error, an error accumulator, nil or an error constructor.
func (e *extractor) errorValue(x ast.Expr) (expr.Expression, error) {
	x = ast.Unparen(x)
	if Code(x) == "nil" {
		return "false", nil
	}
	if id, ok := x.(*ast.Ident); ok && e.opts.Errors[id.Name] {
		return expr.Expression(id.Name), nil
	}
	if name, ok := e.errorList(x); ok {
		return expr.Expression(name), nil
	}
	if v, ok, err := e.errorConstructor(x); ok || err != nil {
		return v, err
	}
	return "", e.diagnose(x, "error", "not a summarized error")
}

// errorListTest lowers len(errs) > 0, len(errs) != 0 and len(errs) == 0 on
// an error accumulator. It reports false for any other expression.
func (e *extractor) errorListTest(x *ast.BinaryExpr) (expr.Expression, bool, error) {
	call, ok := ast.Unparen(x.X).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return "", false, nil
	}
	if id, ok := ast.Unparen(call.Fun).(*ast.Ident); !ok || id.Name != "len" {
		return "", false, nil
	}
	if _, builtin := e.info.Uses[ast.Unparen(call.Fun).(*ast.Ident)].(*types.Builtin); !builtin {
		return "", false, nil
	}
	name, ok := e.errorList(call.Args[0])
	if !ok {
		return "", false, nil
	}
	lit, ok := ast.Unparen(x.Y).(*ast.BasicLit)
	if !ok || lit.Value != "0" {
		return "", true, e.diagnose(x, "errors", "an error accumulator is compared with 0 only")
	}
	switch x.Op {
	case token.GTR, token.NEQ:
		return expr.Expression(name), true, nil
	case token.EQL:
		return expr.Expression("!(" + name + ")"), true, nil
	}
	return "", true, e.diagnose(x, "errors", "unsupported comparison of an error accumulator")
}
