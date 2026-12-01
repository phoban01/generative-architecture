package goflow

import (
	"go/ast"
	"go/types"
)

// Logging calls have no model effect. The frontend drops a statement that
// only logs: a call to a logr.Logger method, a logger local bound from
// controller-runtime's log.FromContext or from a Logger method, and a
// reassignment such as log = log.WithValues(...). A project may declare
// further logging packages (Options.Logging), such as a logger wrapper:
// every callee in them logs, and a local of a type they declare is a logger
// local.
const (
	logrPackage    = "github.com/go-logr/logr"
	runtimeLogging = "sigs.k8s.io/controller-runtime/pkg/log"
	klogPackage    = "k8s.io/klog/v2"
)

// loggingPackages are the built-in packages whose every callee logs or
// formats a log value, such as klog.KObj.
var loggingPackages = map[string]bool{runtimeLogging: true, klogPackage: true}

// loggingCallee reports whether c is a logr.Logger method, a function of a
// built-in logging package, or a callee in a declared logging package.
func (e *extractor) loggingCallee(c Callee) bool {
	if c.Package == logrPackage && c.Receiver == "Logger" {
		return true
	}
	return loggingPackages[c.Package] || e.opts.Logging[c.Package]
}

// logging reports whether s, whose call resolves to c, only logs. The
// statement must be the call itself or bind its result to one logger
// local that is not a model symbol. A call inside the logging call that is
// not itself a logging call, a builtin or a conversion is a diagnostic,
// because dropping the statement would drop that call too.
func (e *extractor) logging(s ast.Stmt, call *ast.CallExpr, c Callee) (bool, error) {
	if !e.loggingCallee(c) {
		return false, nil
	}
	if x, ok := s.(*ast.AssignStmt); ok {
		if len(x.Lhs) != 1 {
			return true, e.diagnose(x, "assign", "unsupported assignment of a logging call")
		}
		id, ok := x.Lhs[0].(*ast.Ident)
		if !ok || id.Name == "_" || !e.loggerVar(id) {
			return true, e.diagnose(x.Lhs[0], "assign", "a logging call must bind a logger local")
		}
		if _, ok := e.opts.Scope[id.Name]; ok {
			return true, e.diagnose(x.Lhs[0], "assign", "logger local "+id.Name+" is a model symbol")
		}
	}
	return true, e.innerCalls(call, func(c Callee) bool { return e.loggingCallee(c) || e.pureCallee(c) }, "a logging call", "the log")
}

// innerCalls diagnoses a call inside call that allow rejects, and a call
// of a function value, because dropping the statement (named by what)
// would drop that call too. Builtins and conversions are allowed.
func (e *extractor) innerCalls(call *ast.CallExpr, allow func(Callee) bool, inside, what string) error {
	var err error
	ast.Inspect(call, func(n ast.Node) bool {
		inner, ok := n.(*ast.CallExpr)
		if !ok || err != nil {
			return err == nil
		}
		if ic, ok := e.callee(inner); ok {
			if !allow(ic) {
				err = e.diagnose(inner, "call", "call to "+ic.String()+" inside "+inside+"; dropping "+what+" would drop it")
			}
			return true
		}
		if tv, ok := e.info.Types[inner.Fun]; ok && (tv.IsType() || tv.IsBuiltin()) {
			return true
		}
		err = e.diagnose(inner, "call", "call of a function value inside "+inside+"; dropping "+what+" would drop it")
		return true
	})
	return err
}

// loggerVar reports whether id names a variable of type logr.Logger, or of
// a type (or pointer to one) a declared logging package declares.
func (e *extractor) loggerVar(id *ast.Ident) bool {
	obj, ok := e.info.ObjectOf(id).(*types.Var)
	if !ok {
		return false
	}
	t := types.Unalias(obj.Type())
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	named, ok := t.(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return false
	}
	pkg := named.Obj().Pkg().Path()
	return pkg == logrPackage && named.Obj().Name() == "Logger" || e.opts.Logging[pkg]
}
