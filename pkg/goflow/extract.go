// Package goflow extracts bounded Go control flow using explicit expression and
// operation summaries. Unknown syntax fails closed. It is not a Go verifier.
package goflow

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/phoban01/generative-architecture/pkg/expr"
	"github.com/phoban01/generative-architecture/pkg/ir"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"strconv"
	"strings"
)

// Node is one step of an extracted program. Kind names the step: branch,
// assign, return, call, or an operation summarized by the caller (a client
// operation key such as get or status.update, or effect for a declared
// external effect). Effect is the identifier of the effect the step
// performs, Consistency the read consistency of a client operation, and
// Bindings map the $placeholders of its summary to model expressions.
type Node struct {
	Callee      string            `yaml:"callee,omitempty"`
	ID          int               `yaml:"id"`
	Kind        string            `yaml:"kind"`
	Effect      string            `yaml:"effect,omitempty"`
	Consistency string            `yaml:"consistency,omitempty"`
	Bindings    map[string]string `yaml:"bindings,omitempty"`
	// Vectors bind a placeholder to one model variable per selected field
	// of the addressed object, in field order; every vector of a node has
	// the same length. A summary update that names a vector placeholder is
	// instantiated once per field (see process.VariantsFor).
	Vectors map[string][]string `yaml:"vectors,omitempty"`
	// Options records the call options a summary keeps, such as the
	// namespace and field selector of a List.
	Options     map[string]string          `yaml:"options,omitempty"`
	Source      string                     `yaml:"go"`
	Line        int                        `yaml:"line"`
	Expression  expr.Expression            `yaml:"expression,omitempty"`
	Next        int                        `yaml:"next"`
	Else        int                        `yaml:"else,omitempty"`
	ReturnError expr.Expression            `yaml:"returnError,omitempty"`
	Updates     map[string]expr.Expression `yaml:"updates,omitempty"`
	Results     []expr.Expression          `yaml:"results,omitempty"`
	// Error names the Results entry bound to the call's error result, so
	// the process lowering can record which outcomes fail.
	Error expr.Expression `yaml:"error,omitempty"`
	// Unmodelled lists the fields an assign node writes without a model
	// value, as root.json.path: the abstraction selects nothing at or
	// below them, so the write changes no model state.
	Unmodelled []string `yaml:"unmodelled,omitempty"`
	// Requeue is the requeue a return node asks the runtime for:
	// ir.RequeueImmediate for Result{Requeue: true}, ir.RequeueAfter for
	// Result{RequeueAfter: d}, empty for none. RequeueAfter keeps the Go
	// source of d; the runtime model uses its own delay.
	Requeue      string `yaml:"requeue,omitempty"`
	RequeueAfter string `yaml:"requeueAfter,omitempty"`
	// inMemory marks an assign node lowered from a built-in object
	// summary, whose call's error result is bound to false.
	inMemory bool
}
type Program struct {
	Entry        int    `yaml:"entry"`
	Nodes        []Node `yaml:"nodes"`
	SourceSHA256 string `yaml:"sourceSha256"`
	MethodSHA256 string `yaml:"methodSha256"`
	// Symbols is the symbol table extraction ended with: the scope the
	// caller gave plus the outcome symbols of summarized errors, such as
	// err_notFound, that the error idioms declared. A generator declares a
	// process local for each of those.
	Symbols map[string]expr.Symbol `yaml:"-"`
	// Locals are the locals the frontend introduced, such as loop indices
	// and elements the abstraction did not declare. A generator declares
	// each as a process local reset at every invocation.
	Locals map[string]expr.Symbol `yaml:"locals,omitempty"`
}

// Return describes one result of the extracted method. Error marks the
// error result. Zero marks a result that is not modelled because every
// return passes the zero value of its type (an empty composite literal such
// as reconcile.Result{}); any other value is a diagnostic, and the result is
// recorded as the empty expression. Requeue, with Zero, also accepts a
// reconcile result literal that asks for a requeue (see Node.Requeue).
type Return struct {
	Type    string
	Error   bool
	Zero    bool
	Requeue bool
}

// Convert lowers a Go expression that must have the given model type. It is an
// alias so callbacks written against the plain function type keep compiling.
type Convert = func(ast.Expr, string) (expr.Expression, error)

// Summary callbacks must verify any helpers they abstract. The same frontend
// handles all control flow; callbacks describe effects and representation only.
// In typed mode an expression statement or assignment whose right-hand side
// is a call to a resolved symbol is matched against External first (a
// declared external effect becomes a node of kind effect), then offered to
// Call; Statement then sees any statement both declined. A call to a symbol
// nothing declares is a diagnostic naming the callee.
type Options struct {
	File, Receiver, Method string
	Compiler               expr.Compiler
	Scope                  map[string]expr.Symbol
	Bindings               map[string]expr.Expression
	Errors                 map[string]bool
	Targets                map[string]string
	Returns                []Return
	External               map[Callee]ir.Effect
	// Pure names callees with no model effect beyond the built-in pure
	// helpers, such as a clock the controller reads (ADR-0012).
	Pure map[Callee]bool
	// Logging names packages whose calls only log, such as a project's
	// logger wrapper: every callee in them is a logging call, and a local
	// of a type they declare is a logger local (ADR-0014).
	Logging map[string]bool
	// Objects reports whether a local is an abstracted object local: a
	// summarized call may bind one as a result without a model symbol, as
	// an owner read does (ADR-0015).
	Objects func(local string) bool
	// NilLocal gives the expression that says an object local a helper
	// read bound is present, so local == nil lowers to its negation.
	NilLocal func(local string) (expr.Expression, bool)
	// Aliases maps a selection on a local, as gofmt prints it, to the
	// object local it holds, such as a scope's clusterScope.AWSCluster to
	// awsCluster (ADR-0015). A field path through the selection, and the
	// selection as an object argument, lower as if they named the local.
	Aliases map[string]string
	Call    func(Callee, *ast.CallExpr, Convert) (Node, bool, error)
	// ElementCall summarizes a call whose object is the loop element root
	// for one of its identities, id (see FanOut).
	ElementCall func(c Callee, call *ast.CallExpr, root, id string, convert Convert) (Node, bool, error)
	// Outside names the statements the model does not read, by their text
	// as gofmt prints them, with the bindings of their results (ADR-0013).
	Outside map[string]OutsideStatement
	Field   func(root string, jsonPath []string) (expr.Expression, bool)
	// MapKeys names the selected keys of the map field at jsonPath of
	// root. A map-literal assignment to that field replaces the whole map,
	// so each selected key it omits takes its absent value. Without
	// MapKeys the frontend cannot know the other selected keys and updates
	// only the listed ones; a caller whose abstraction selects several keys
	// of one map must set it.
	MapKeys   func(root string, jsonPath []string) []string
	Statement func(ast.Stmt, Convert) (Node, bool, error)
}

func Code(n ast.Node) string {
	var b bytes.Buffer
	_ = format.Node(&b, token.NewFileSet(), n)
	return b.String()
}
func Hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func FindMethod(f *ast.File, receiver, method string) *ast.FuncDecl {
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != method {
			continue
		}
		if receiver == "" && fn.Recv == nil {
			return fn
		}
		if fn.Recv != nil && len(fn.Recv.List) == 1 && (Code(fn.Recv.List[0].Type) == "*"+receiver || Code(fn.Recv.List[0].Type) == receiver) {
			return fn
		}
	}
	return nil
}

type extractor struct {
	opts    Options
	program Program
	fset    *token.FileSet
	info    *types.Info // nil in text mode; set by ExtractTyped
	// diagnostics collects every skipped statement's failure.
	diagnostics []*Diagnostic
	// results maps each local that holds a reconcile result literal for
	// good to that literal (see resultLocals).
	results map[types.Object]*ast.CompositeLit
	// method is the body of the extracted method; closures are the
	// function literals bound once to its locals, and frames the inlined
	// closure calls in progress (see closures.go).
	method   *ast.BlockStmt
	closures map[*types.Var]*ast.FuncLit
	frames   []inlineFrame
	// files are the syntax files of the package, where receiver methods
	// called in a return statement are found (see tailcall.go), and
	// receiver is the receiver type of the extracted method without the
	// pointer: a tail call must be a method of the same type.
	files    []*ast.File
	receiver types.Type
	// defers are the deferred function literals in force at the statement
	// being lowered, outermost first; namedError is the method's named
	// error result, which a deferred body may set; inDefer marks the
	// lowering of a deferred body (see defers.go).
	defers     []*ast.FuncLit
	namedError string
	inDefer    bool
	// loops are the range loops being lowered, innermost last.
	loops []loopFrame
	// outside binds the results of outside statements, per statement.
	outside map[*types.Var][]outsideBinding
	// outsideText indexes Options.Outside by trimmed statement text.
	outsideText map[string]OutsideStatement
}

func (e *extractor) expression(n ast.Expr, want string) (expr.Expression, error) {
	v, err := e.translate(n)
	if err != nil {
		return "", err
	}
	if _, err = e.opts.Compiler.Compile(v, e.opts.Scope, want); err != nil {
		return "", e.unsupported(n, err)
	}
	return v, nil
}
func (e *extractor) translate(n ast.Expr) (expr.Expression, error) {
	if v, ok := e.opts.Bindings[Code(n)]; ok {
		return v, nil
	}
	switch x := n.(type) {
	case *ast.ParenExpr:
		v, err := e.translate(x.X)
		return "(" + v + ")", err
	case *ast.Ident:
		if e.info != nil {
			if arg, ok := e.boundArgument(e.info.Uses[x]); ok {
				return e.translate(arg)
			}
			if v, ok, err := e.typedIdent(x); ok || err != nil {
				return v, err
			}
		}
		if x.Name == "true" || x.Name == "false" {
			return expr.Expression(x.Name), nil
		}
		if _, ok := e.opts.Scope[x.Name]; ok {
			return expr.Expression(x.Name), nil
		}
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			v, err := strconv.Unquote(x.Value)
			return expr.Expression(strconv.Quote(v)), err
		}
		if x.Kind == token.INT {
			v, err := strconv.ParseInt(x.Value, 0, 64)
			return expr.Expression(strconv.FormatInt(v, 10)), err
		}
	case *ast.SelectorExpr:
		if e.info != nil {
			if v, ok, err := e.selector(x); ok || err != nil {
				return v, err
			}
		}
		v, err := e.translate(x.X)
		if err == nil {
			return v + "." + expr.Expression(x.Sel.Name), nil
		}
	case *ast.IndexExpr:
		if e.info != nil {
			if v, ok := e.mapEntry(x); ok {
				return v, nil
			}
			if v, ok, err := e.listIndex(x); ok || err != nil {
				return v, err
			}
		}
	case *ast.CallExpr:
		if e.info != nil {
			if v, ok, err := e.conversion(x); ok || err != nil {
				return v, err
			}
			if v, ok, err := e.builtinCall(x); ok || err != nil {
				return v, err
			}
			if v, ok, err := e.idiom(x); ok || err != nil {
				return v, err
			}
			if v, ok, err := e.metaIdiom(x); ok || err != nil {
				return v, err
			}
			if v, ok, err := e.conditionRead(x); ok || err != nil {
				return v, err
			}
		}
	case *ast.StarExpr:
		if e.info != nil {
			if v, ok, err := e.deref(x); ok || err != nil {
				return v, err
			}
		}
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			// Taking the address of a model value changes nothing.
			return e.translate(x.X)
		}
		if x.Op == token.NOT || x.Op == token.SUB {
			v, err := e.translate(x.X)
			return expr.Expression(x.Op.String()) + "(" + v + ")", err
		}
	case *ast.BinaryExpr:
		if e.info != nil {
			// len(errs) > 0 on an error accumulator is the accumulator.
			if v, ok, err := e.errorListTest(x); ok || err != nil {
				return v, err
			}
			if v, ok, err := e.conditionNilTest(x); ok || err != nil {
				return v, err
			}
		}
		if Code(x.Y) == "nil" && (x.Op == token.EQL || x.Op == token.NEQ) {
			// err != nil tests a summarized error; an error filter such
			// as client.IgnoreNotFound(err) is tested the same way.
			var v expr.Expression
			var ok bool
			var err error
			if e.info != nil {
				if v, ok, err := e.outsideError(x); ok || err != nil {
					return v, err
				}
			}
			if e.opts.Errors[Code(x.X)] {
				v, err = e.translate(x.X)
				ok = true
			} else if id, isIdent := ast.Unparen(x.X).(*ast.Ident); isIdent && e.opts.NilLocal != nil {
				// An object local a helper read may leave nil, such as an
				// owner that is not set, tests as the expression the caller
				// gives for its presence (ADR-0015).
				v, ok = e.opts.NilLocal(id.Name)
			}
			if !ok && err == nil {
				v, ok, err = e.errorFilter(x.X)
			}
			if err != nil {
				return "", err
			}
			if !ok && e.info != nil {
				v, ok, err = e.nilTest(x)
				if err != nil {
					return "", err
				}
				if ok {
					return v, nil
				}
			}
			if ok {
				if x.Op == token.EQL {
					return "!(" + v + ")", nil
				}
				return v, nil
			}
		}
		switch x.Op {
		case token.EQL, token.NEQ, token.LAND, token.LOR, token.ADD, token.SUB, token.LSS, token.LEQ, token.GTR, token.GEQ:
			a, err := e.translate(x.X)
			if err != nil {
				return "", err
			}
			b, err := e.translate(x.Y)
			if err != nil {
				return "", err
			}
			return "(" + a + " " + expr.Expression(x.Op.String()) + " " + b + ")", nil
		}
	}
	return "", e.diagnose(n, "expression", "unsupported Go expression")
}
func (e *extractor) add(n Node, source ast.Node, next, other int) int {
	n.ID = len(e.program.Nodes)
	n.Source = Code(source)
	n.Line = e.fset.Position(source.Pos()).Line
	n.Next = next
	n.Else = other
	e.program.Nodes = append(e.program.Nodes, n)
	return n.ID
}

// kindUnsupported marks the terminal node that stands for a skipped
// statement at the end of a block. It exists only in a failed extraction.
const kindUnsupported = "unsupported"

// block lowers stmts last-first. A statement that fails with a located
// diagnostic is recorded and skipped: control passes from the statement
// before it to the one after it, and no node stands for it. When nothing
// follows, a terminal node of kind unsupported takes its place, so the
// skip adds no false fallthrough. Any other error stops extraction.
func (e *extractor) block(stmts []ast.Stmt, next int) (int, error) {
	// A deferred literal is in force for the statements after it; the
	// defers of the enclosing blocks stay in force throughout.
	outer := e.defers
	defer func() { e.defers = outer }()
	for i := len(stmts) - 1; i >= 0; i-- {
		e.defers = activeDefers(outer, stmts, i)
		n, err := e.statement(stmts[i], next)
		if err != nil {
			ds, ok := AsDiagnostics(err)
			if !ok {
				return 0, err
			}
			e.diagnostics = append(e.diagnostics, ds...)
			if next < 0 {
				next = e.add(Node{Kind: kindUnsupported}, stmts[i], -1, 0)
			}
			continue
		}
		next = n
	}
	return next, nil
}
func (e *extractor) statement(s ast.Stmt, next int) (int, error) {
	if e.info != nil {
		if id, ok, err := e.outsideStatement(s, next); ok || err != nil {
			return id, err
		}
	}
	var callee *Callee
	if call := statementCall(s); call != nil {
		if c, ok := e.callee(call); ok {
			callee = &c
			n, ok, err := e.summarizeCall(c, call)
			var fan *FanOut
			if errors.As(err, &fan) {
				return e.fanOut(fan, c, call, s, next)
			}
			if err != nil {
				return 0, err
			}
			if ok {
				return e.summarized(n, s, next)
			}
			// A statement that only logs has no model effect and
			// adds no node.
			if ok, err := e.logging(s, call, c); ok || err != nil {
				return next, err
			}
			// A statement that only calls a pure helper has no model
			// effect either.
			if ok, err := e.pure(s, call, c); ok || err != nil {
				return next, err
			}
		}
	}
	if e.opts.Statement != nil {
		n, ok, err := e.opts.Statement(s, e.expression)
		if err != nil {
			return 0, err
		}
		if ok {
			return e.summarized(n, s, next)
		}
	}
	if e.info != nil {
		// A return inside an inlined closure assigns its results; inside an
		// inlined tail call it is a return of the extracted method.
		if len(e.frames) > 0 && !e.frames[len(e.frames)-1].tail {
			if ret, ok := s.(*ast.ReturnStmt); ok {
				return e.inlineReturn(ret, e.frames[len(e.frames)-1])
			}
		}
		if e.localDecl(s) {
			return next, nil
		}
		if x, ok := s.(*ast.RangeStmt); ok {
			return e.rangeStmt(x, next)
		}
		if x, ok := s.(*ast.BranchStmt); ok {
			if id, ok, err := e.branchStmt(x); ok || err != nil {
				return id, err
			}
		}
		if id, ok, err := e.closureStatement(s, next); ok || err != nil {
			return id, err
		}
		if id, ok, err := e.typedStatement(s, next); ok || err != nil {
			return id, err
		}
		if id, ok, err := e.deferStatement(s, next); ok || err != nil {
			return id, err
		}
		if id, ok, err := e.finalizerStatement(s, next); ok || err != nil {
			return id, err
		}
		if id, ok, err := e.conditionStatement(s, next); ok || err != nil {
			return id, err
		}
		if id, ok, err := e.errorListStatement(s, next); ok || err != nil {
			return id, err
		}
		if x, ok := s.(*ast.AssignStmt); ok {
			if id, ok, err := e.localAssign(x, next); ok || err != nil {
				return id, err
			}
		}
	}
	switch x := s.(type) {
	case *ast.IfStmt:
		yes, err := e.block(x.Body.List, next)
		if err != nil {
			return 0, err
		}
		if e.info != nil {
			// if controllerutil.AddFinalizer(obj, f) { ... } branches on the
			// finalizer's absence and sets it on the way in.
			if id, ok, err := e.finalizerBranch(x, yes, next); ok || err != nil {
				return id, err
			}
		}
		no := next
		if x.Else != nil {
			switch y := x.Else.(type) {
			case *ast.BlockStmt:
				no, err = e.block(y.List, next)
			case *ast.IfStmt:
				no, err = e.statement(y, next)
			default:
				err = e.diagnose(x.Else, "else", "unsupported else clause")
			}
			if err != nil {
				return 0, err
			}
		}
		condition, err := e.expression(x.Cond, "bool")
		if err != nil {
			return 0, err
		}
		branch := e.add(Node{Kind: "branch", Expression: condition}, x.Cond, yes, no)
		if x.Init != nil {
			return e.statement(x.Init, branch)
		}
		return branch, nil
	case *ast.SwitchStmt:
		return e.switchStmt(x, next)
	case *ast.ReturnStmt:
		if e.inDefer {
			return 0, e.diagnose(s, "defer", "a return inside a deferred body is not modelled")
		}
		if id, ok, err := e.tailCall(x, next); ok || err != nil {
			return id, err
		}
		if len(x.Results) != len(e.opts.Returns) {
			return 0, e.diagnose(s, "return", fmt.Sprintf("unsupported return arity %d; expected %d", len(x.Results), len(e.opts.Returns)))
		}
		values := []expr.Expression{}
		var requeue, after string
		for i, result := range x.Results {
			r := e.opts.Returns[i]
			var v expr.Expression
			var err error
			if r.Zero {
				switch {
				case zeroComposite(result):
				case r.Requeue && e.info != nil:
					requeue, after, err = e.requeue(result)
				default:
					return 0, e.diagnose(result, "return", "result must be the zero value of its type")
				}
			} else if r.Error && Code(result) == "nil" {
				v = "false"
			} else if f, ok, ferr := e.errorFilter(result); ok && r.Error {
				v, err = f, ferr
			} else if c, ok, cerr := e.errorConstructor(result); ok && r.Error {
				v, err = c, cerr
			} else {
				if r.Error && !e.opts.Errors[Code(result)] {
					return 0, e.diagnose(result, "error", "unsummarized returned error")
				}
				v, err = e.expression(result, r.Type)
			}
			if err != nil {
				return 0, err
			}
			values = append(values, v)
		}
		n := Node{Kind: "return", Results: values, Requeue: requeue, RequeueAfter: after}
		if len(values) > 0 {
			n.Expression = values[0]
		}
		if len(values) > 1 {
			n.ReturnError = values[1]
		}
		if len(e.defers) > 0 {
			return e.deferredReturn(n, s)
		}
		return e.add(n, s, -1, 0), nil
	case *ast.AssignStmt:
		if len(x.Lhs) == 1 && len(x.Rhs) == 1 && (x.Tok == token.ASSIGN || x.Tok == token.DEFINE) {
			target, ok := e.opts.Targets[Code(x.Lhs[0])]
			if ok {
				symbol, ok := e.opts.Scope[target]
				if !ok {
					return 0, e.diagnose(x, "assign", "unknown assignment target "+target)
				}
				v, err := e.expression(x.Rhs[0], symbol.Type)
				if err != nil {
					return 0, err
				}
				return e.add(Node{Kind: "assign", Updates: map[string]expr.Expression{target: v}}, s, next, 0), nil
			}
		}
	}
	if callee != nil {
		// A method of the receiver that nothing declares is part of the
		// reconcile: its body inlines at the call (see tailcall.go).
		if call := statementCall(s); call != nil {
			if id, ok, err := e.inlineMethod(s, call, next); ok || err != nil {
				return id, err
			}
		}
		return 0, e.diagnose(s, "call", "unsummarized call to "+callee.String()+"; declare it as a client operation or an external effect")
	}
	return 0, e.diagnose(s, statementKind(s), "unsupported Go statement")
}

// Extract lowers the selected method of a single parsed file. Identifiers are
// resolved by name against Options; see ExtractTyped for symbol resolution.
func Extract(source []byte, opts Options) (*Program, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, opts.File, source, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	method := FindMethod(f, opts.Receiver, opts.Method)
	if method == nil || method.Body == nil {
		return nil, fmt.Errorf("method not found: %s.%s", opts.Receiver, opts.Method)
	}
	return (&extractor{opts: opts, fset: fset}).run(source, method)
}

// run lowers method's body. Scope and Errors are copied so that symbols the
// extractor declares itself never leak back into the caller's Options.
func (e *extractor) run(source []byte, method *ast.FuncDecl) (*Program, error) {
	e.opts.Scope = copyScope(e.opts.Scope)
	e.opts.Errors = copyErrors(e.opts.Errors)
	if e.info != nil {
		e.declareErrors(method)
		for _, r := range e.opts.Returns {
			if r.Zero && r.Requeue {
				e.results = e.resultLocals(method.Body)
			}
		}
	}
	e.program.SourceSHA256 = Hash(source)
	e.program.MethodSHA256 = Hash([]byte(Code(method)))
	var err error
	e.program.Entry, err = e.block(method.Body.List, -1)
	if err != nil {
		return nil, err
	}
	for _, n := range e.program.Nodes {
		if n.Kind != "return" && n.Kind != kindUnsupported && (n.Next < 0 || (n.Kind == "branch" && n.Else < 0)) {
			e.diagnostics = append(e.diagnostics, &Diagnostic{File: e.opts.File, Line: n.Line, Construct: "fallthrough", Reason: "unsupported fallthrough: control reaches the end of the method without a return", Source: n.Source})
		}
	}
	// Any diagnostic fails the extraction: no program is returned, so no
	// IR is written for a method with a skipped statement.
	if err := diagnosticsError(e.diagnostics); err != nil {
		return nil, err
	}
	e.program.Symbols = e.opts.Scope
	return &e.program, nil
}

// VerifyDeclarations pins explicitly summarized local helper bodies and values.
// Normalize before hashing so formatting-only edits do not invalidate semantics.
func VerifyDeclarations(source []byte, expected map[string]string) (map[string]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), "summaries.go", source, 0)
	if err != nil {
		return nil, err
	}
	found := map[string]string{}
	for _, d := range f.Decls {
		switch x := d.(type) {
		case *ast.FuncDecl:
			if x.Recv == nil {
				found[x.Name.Name] = Code(x)
			}
		case *ast.GenDecl:
			for _, sp := range x.Specs {
				v, ok := sp.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, n := range v.Names {
					if i < len(v.Values) {
						found[n.Name] = Code(v.Values[i])
					}
				}
			}
		}
	}
	out := map[string]string{}
	for name, want := range expected {
		actual, ok := found[name]
		if !ok {
			return nil, fmt.Errorf("missing summarized declaration %s", name)
		}
		if strings.HasPrefix(strings.TrimSpace(want), "func ") {
			p, err := parser.ParseFile(token.NewFileSet(), "expected.go", "package p\n"+want, 0)
			if err != nil {
				return nil, err
			}
			want = Code(p.Decls[0])
		} else {
			x, err := parser.ParseExpr(want)
			if err != nil {
				return nil, err
			}
			want = Code(x)
		}
		if want != actual {
			return nil, fmt.Errorf("helper or value %s changed; its explicit summary needs review", name)
		}
		out[name] = Hash([]byte(actual))
	}
	return out, nil
}

// switchStmt lowers a switch to a chain of branch nodes, one per case
// expression, tried in source order; a case list shares one body. With a tag
// each branch tests tag == literal (constants lower to literals in typed
// mode); without one each case expression is itself the condition. The
// default clause, wherever it appears, is the final else. fallthrough and
// non-literal cases are diagnostics.
func (e *extractor) switchStmt(x *ast.SwitchStmt, next int) (int, error) {
	var def *ast.CaseClause
	var cases []*ast.CaseClause
	for _, s := range x.Body.List {
		c, ok := s.(*ast.CaseClause)
		if !ok {
			return 0, e.diagnose(s, "switch", "unsupported switch clause")
		}
		if len(c.Body) > 0 {
			if b, ok := c.Body[len(c.Body)-1].(*ast.BranchStmt); ok && b.Tok == token.FALLTHROUGH {
				return 0, e.diagnose(b, "fallthrough", "unsupported fallthrough: each case must end its own flow")
			}
		}
		if c.List == nil {
			if def != nil {
				return 0, e.diagnose(c, "switch", "duplicate default clause")
			}
			def = c
			continue
		}
		cases = append(cases, c)
	}
	chain := next
	var err error
	if def != nil {
		if chain, err = e.block(def.Body, next); err != nil {
			return 0, err
		}
	}
	var tag expr.Expression
	if x.Tag != nil {
		if tag, err = e.translate(x.Tag); err != nil {
			return 0, err
		}
	}
	for i := len(cases) - 1; i >= 0; i-- {
		body, err := e.block(cases[i].Body, next)
		if err != nil {
			return 0, err
		}
		for j := len(cases[i].List) - 1; j >= 0; j-- {
			ex := cases[i].List[j]
			var condition expr.Expression
			if x.Tag != nil {
				lit, err := e.caseLiteral(ex)
				if err != nil {
					return 0, err
				}
				condition = "(" + tag + " == " + lit + ")"
				if _, err = e.opts.Compiler.Compile(condition, e.opts.Scope, "bool"); err != nil {
					return 0, e.unsupported(ex, err)
				}
			} else if condition, err = e.expression(ex, "bool"); err != nil {
				return 0, err
			}
			chain = e.add(Node{Kind: "branch", Expression: condition}, ex, body, chain)
		}
	}
	if x.Init != nil {
		return e.statement(x.Init, chain)
	}
	return chain, nil
}

// caseLiteral lowers a case expression of a tagged switch: a string or int
// literal, or in typed mode a constant of basic kind.
func (e *extractor) caseLiteral(ex ast.Expr) (expr.Expression, error) {
	switch v := ast.Unparen(ex).(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING || v.Kind == token.INT {
			return e.translate(v)
		}
	case *ast.Ident:
		if e.info != nil {
			if _, ok := e.info.Uses[v].(*types.Const); ok {
				return e.translate(v)
			}
		}
	case *ast.SelectorExpr:
		if e.info != nil {
			if _, ok := e.info.Uses[v.Sel].(*types.Const); ok {
				return e.translate(v)
			}
		}
	}
	return "", e.diagnose(ex, "case", "unsupported case expression; expected a string or int literal")
}

// summarized adds a node a summary callback produced for s. In typed mode an
// assignment binds each left-hand name to the node's Results so the summary
// can update the corresponding model symbols.
func (e *extractor) summarized(n Node, s ast.Stmt, next int) (int, error) {
	if x, ok := s.(*ast.AssignStmt); ok && e.info != nil && n.inMemory {
		// An in-memory call summary: its only result is an error, which
		// is nil.
		if len(x.Lhs) != 1 {
			return 0, e.diagnose(x, "assign", "unsupported assignment of a summarized call")
		}
		id, ok := x.Lhs[0].(*ast.Ident)
		if !ok {
			return 0, e.diagnose(x.Lhs[0], "assign", "unsupported assignment target")
		}
		if id.Name != "_" {
			target := id.Name
			if t, ok := e.opts.Targets[id.Name]; ok {
				target = t
			}
			if err := e.succeed(&n, x, target); err != nil {
				return 0, err
			}
		}
	} else if x, ok := s.(*ast.AssignStmt); ok && e.info != nil {
		var err error
		if n, err = e.bindResults(n, x); err != nil {
			return 0, err
		}
	}
	return e.add(n, s, next, 0), nil
}

// statementCall returns the call a statement consists of: an expression
// statement that is a call, or an assignment from a single call.
func statementCall(s ast.Stmt) *ast.CallExpr {
	switch x := s.(type) {
	case *ast.ExprStmt:
		if call, ok := x.X.(*ast.CallExpr); ok {
			return call
		}
	case *ast.AssignStmt:
		if len(x.Rhs) == 1 && (x.Tok == token.ASSIGN || x.Tok == token.DEFINE) {
			if call, ok := x.Rhs[0].(*ast.CallExpr); ok {
				return call
			}
		}
	}
	return nil
}

func copyScope(s map[string]expr.Symbol) map[string]expr.Symbol {
	out := make(map[string]expr.Symbol, len(s))
	for k, v := range s {
		out[k] = v
	}
	return out
}
func copyErrors(s map[string]bool) map[string]bool {
	out := make(map[string]bool, len(s))
	for k, v := range s {
		out[k] = v
	}
	return out
}

// statementKind names a statement for diagnostics.
func statementKind(s ast.Stmt) string {
	switch s.(type) {
	case *ast.ForStmt:
		return "for"
	case *ast.RangeStmt:
		return "range"
	case *ast.SwitchStmt, *ast.TypeSwitchStmt:
		return "switch"
	case *ast.SelectStmt:
		return "select"
	case *ast.GoStmt:
		return "go"
	case *ast.DeferStmt:
		return "defer"
	case *ast.AssignStmt:
		return "assign"
	case *ast.ExprStmt:
		return "call"
	case *ast.DeclStmt:
		return "declaration"
	case *ast.LabeledStmt, *ast.BranchStmt:
		return "label"
	case *ast.IncDecStmt:
		return "incdec"
	case *ast.SendStmt:
		return "send"
	}
	return "statement"
}
