package goflow

import (
	"fmt"
	"github.com/phoban01/generative-architecture/pkg/expr"
	"go/ast"
	"go/constant"
	"go/types"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// ExtractTyped lowers a loaded method using its package's type information.
// Identifiers resolve by symbol rather than by name: locals and parameters map
// to their Scope entry, and constants lower to their literal value. Everything
// else behaves as Extract.
func ExtractTyped(l Loaded, opts Options) (*Program, error) {
	if l.Package == nil || l.Package.TypesInfo == nil || l.Package.Fset == nil {
		return nil, fmt.Errorf("ExtractTyped requires a package with type information")
	}
	if l.Func == nil || l.Func.Body == nil {
		return nil, fmt.Errorf("ExtractTyped requires a method with a body")
	}
	source, err := l.source()
	if err != nil {
		return nil, err
	}
	if opts.File == "" {
		opts.File = l.Path
	}
	e := &extractor{opts: opts, fset: l.Package.Fset, info: l.Package.TypesInfo, method: l.Func.Body, files: l.Package.Syntax}
	if l.Func.Recv != nil && len(l.Func.Recv.List) == 1 {
		e.receiver = deref(l.Package.TypesInfo.TypeOf(l.Func.Recv.List[0].Type))
	}
	e.collectClosures()
	if err := e.collectOutside(); err != nil {
		return nil, err
	}
	return e.run(source, l.Func)
}

// Callee identifies a called function or method by symbol: the package that
// declares it, the receiver type name without pointer (empty for functions)
// and the function or method name.
type Callee struct {
	Package  string `yaml:"package,omitempty"`
	Receiver string `yaml:"receiver,omitempty"`
	Method   string `yaml:"method"`
}

// callee resolves the symbol a call invokes. It reports false in text mode and
// for calls that are not to a declared function or method, such as calls of
// function values, conversions and builtins.
func (e *extractor) callee(call *ast.CallExpr) (Callee, bool) {
	if e.info == nil {
		return Callee{}, false
	}
	return ResolveCallee(e.info, call)
}

// ResolveCallee resolves the symbol a call invokes through type
// information, as the frontend does: the declaring package, the receiver
// type name without pointer and the method or function name. It reports
// false for calls of function values, conversions and builtins.
func ResolveCallee(info *types.Info, call *ast.CallExpr) (Callee, bool) {
	e := &extractor{info: info}
	var obj types.Object
	switch f := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		obj = e.info.Uses[f]
	case *ast.SelectorExpr:
		if sel, ok := e.info.Selections[f]; ok {
			if sel.Kind() != types.MethodVal {
				return Callee{}, false
			}
			return calleeOf(sel.Obj(), sel.Recv())
		}
		obj = e.info.Uses[f.Sel]
	}
	if c, ok := aliasOf(obj); ok {
		return c, true
	}
	return calleeOf(obj, nil)
}

// calleeOf builds a Callee for a function object; recv overrides the
// receiver type for a method selected through an interface or embedding.
func calleeOf(obj types.Object, recv types.Type) (Callee, bool) {
	fn, ok := obj.(*types.Func)
	if !ok {
		return Callee{}, false
	}
	c := Callee{Method: fn.Name()}
	if fn.Pkg() != nil {
		c.Package = fn.Pkg().Path()
	}
	if recv == nil && fn.Signature().Recv() != nil {
		recv = fn.Signature().Recv().Type()
	}
	if recv != nil {
		if p, ok := types.Unalias(recv).(*types.Pointer); ok {
			recv = p.Elem()
		}
		if named, ok := types.Unalias(recv).(*types.Named); ok {
			c.Receiver = named.Obj().Name()
		}
	}
	return c, true
}

// declareErrors registers every name an assignment in body binds to a value
// of type error: it joins Errors and is declared as a bool in Scope so that
// err != nil lowers to it. Statements are lowered last-first, so this runs
// before the body is translated. The assignment itself must still be
// summarized for extraction to succeed.
func (e *extractor) declareErrors(method *ast.FuncDecl) {
	body := method.Body
	// A named error result is set by deferred bodies and returned by every
	// return under them (see defers.go).
	if method.Type.Results != nil {
		for _, f := range method.Type.Results.List {
			for _, name := range f.Names {
				if obj := e.info.ObjectOf(name); obj != nil && isErrorType(obj.Type()) && name.Name != "_" {
					e.namedError = name.Name
					e.opts.Errors[name.Name] = true
					if _, ok := e.opts.Scope[name.Name]; !ok {
						e.opts.Scope[name.Name] = expr.Symbol{Type: "bool", Quint: name.Name}
					}
				}
			}
		}
	}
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

// bindResults records one Results target per left-hand side of a summarized
// assignment: "" for the blank identifier, otherwise the Scope symbol the name
// maps to (through Targets when present).
func (e *extractor) bindResults(n Node, x *ast.AssignStmt) (Node, error) {
	if len(n.Results) > 0 {
		return n, e.diagnose(x, "assign", "summary may not set results for an assignment")
	}
	for _, lhs := range x.Lhs {
		id, ok := lhs.(*ast.Ident)
		if !ok {
			return n, e.diagnose(lhs, "assign", "unsupported assignment target")
		}
		if id.Name == "_" {
			n.Results = append(n.Results, "")
			continue
		}
		target := id.Name
		if t, ok := e.opts.Targets[id.Name]; ok {
			target = t
		}
		if _, ok := e.opts.Scope[target]; !ok {
			if e.opts.Objects != nil && e.opts.Objects(id.Name) {
				// An object local the summary reads into has no symbol of
				// its own; its fields are the snapshot the summary binds.
				n.Results = append(n.Results, "")
				continue
			}
			return n, e.diagnose(lhs, "assign", "unknown assignment target "+target)
		}
		n.Results = append(n.Results, expr.Expression(target))
		if obj := e.info.ObjectOf(id); obj != nil && isErrorType(obj.Type()) {
			n.Error = expr.Expression(target)
		}
	}
	return n, nil
}

// isErrorType reports whether t is the predeclared error interface.
func isErrorType(t types.Type) bool {
	return types.Identical(t, types.Universe.Lookup("error").Type())
}

// selector lowers a selector expression through type information. A field
// selection rooted at a local or parameter becomes the JSON path of its
// struct tags and is mapped to a model expression by Options.Field; an
// unmapped field is a diagnostic. A package-qualified constant lowers to its
// literal. Other selectors fall back to name-based lowering, as does any
// field selection when no Field callback is configured.
func (e *extractor) selector(x *ast.SelectorExpr) (expr.Expression, bool, error) {
	if c, ok := e.info.Uses[x.Sel].(*types.Const); ok {
		if _, isPkg := e.info.Uses[rootIdent(x.X)].(*types.PkgName); isPkg {
			v, err := e.constant(x, c)
			return v, true, err
		}
	}
	if e.opts.Field == nil {
		return "", false, nil
	}
	sel, ok := e.info.Selections[x]
	if !ok || sel.Kind() != types.FieldVal {
		return "", false, nil
	}
	root, path, err := e.fieldPath(x)
	if err != nil {
		return "", true, err
	}
	if v, ok := e.opts.Field(root, path); ok {
		return v, true, nil
	}
	return "", true, e.diagnose(x, "field", "unmapped field "+root+"."+strings.Join(path, "."))
}

// fieldPath walks a chain of field selections down to its root identifier,
// returning the root's name and the JSON path of every hop, including
// promoted fields of inlined embedded structs.
func (e *extractor) fieldPath(x *ast.SelectorExpr) (string, []string, error) {
	var hops []*ast.SelectorExpr
	var n ast.Expr = x
	alias := ""
	for {
		s, ok := ast.Unparen(n).(*ast.SelectorExpr)
		if !ok {
			break
		}
		// An aliased selection, such as a scope's clusterScope.AWSCluster,
		// is the object local it holds (ADR-0015).
		if local, ok := e.opts.Aliases[Code(s)]; ok {
			alias = local
			break
		}
		sel, ok := e.info.Selections[s]
		if !ok || sel.Kind() != types.FieldVal {
			return "", nil, e.diagnose(s, "field", "unsupported selector")
		}
		hops = append(hops, s)
		n = s.X
	}
	var path []string
	for i := len(hops) - 1; i >= 0; i-- {
		segment, err := jsonPath(e.info.Selections[hops[i]])
		if err != nil {
			return "", nil, e.diagnose(hops[i], "field", err.Error())
		}
		path = append(path, segment...)
	}
	if alias != "" {
		return alias, path, nil
	}
	root, ok := ast.Unparen(n).(*ast.Ident)
	if !ok {
		return "", nil, e.diagnose(n, "field", "field selection must be rooted at an identifier")
	}
	if _, ok := e.info.Uses[root].(*types.Var); !ok {
		return "", nil, e.diagnose(root, "field", "field selection must be rooted at a variable")
	}
	if bound, ok := e.boundRoot(root); ok {
		return bound, path, nil
	}
	return root.Name, path, nil
}

// jsonPath returns the JSON names along a field selection, following the
// same tag rules as encoding/json: the tag name, else the Go field name;
// inlined embedded structs contribute nothing; "-" and unexported fields are
// not serialized.
func jsonPath(sel *types.Selection) ([]string, error) {
	t := sel.Recv()
	var path []string
	for _, i := range sel.Index() {
		st, ok := deref(t).Underlying().(*types.Struct)
		if !ok {
			return nil, fmt.Errorf("field selection traverses a non-struct")
		}
		f := st.Field(i)
		if !f.Exported() {
			return nil, fmt.Errorf("unexported field %s is not serialized", f.Name())
		}
		name, serialized := jsonName(st, i)
		if !serialized {
			return nil, fmt.Errorf("field %s is not serialized", f.Name())
		}
		if name != "" {
			path = append(path, name)
		}
		t = f.Type()
	}
	return path, nil
}

// jsonName returns the JSON name of field i of st: the tag name, else the
// Go field name, or "" for an inlined embedded struct. It reports false for
// a field encoding/json does not serialize.
func jsonName(st *types.Struct, i int) (string, bool) {
	f := st.Field(i)
	if !f.Exported() {
		return "", false
	}
	tag := strings.Split(reflect.StructTag(st.Tag(i)).Get("json"), ",")
	switch name := tag[0]; {
	case name == "-":
		return "", false
	case name == "" && (f.Embedded() || slices.Contains(tag[1:], "inline")):
		return "", true
	case name == "":
		return f.Name(), true
	default:
		return name, true
	}
}

func deref(t types.Type) types.Type {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		return p.Elem()
	}
	return t
}

// rootIdent returns the identifier a selector chain starts from, or nil.
func rootIdent(n ast.Expr) *ast.Ident {
	for {
		switch x := ast.Unparen(n).(type) {
		case *ast.Ident:
			return x
		case *ast.SelectorExpr:
			n = x.X
		default:
			return nil
		}
	}
}

// typedIdent resolves an identifier through type information. It reports
// false when the identifier is not a symbol it understands, in which case
// translate falls back to name-based resolution.
func (e *extractor) typedIdent(x *ast.Ident) (expr.Expression, bool, error) {
	if v, ok, err := e.outsideIdent(x); ok || err != nil {
		return v, ok, err
	}
	switch o := e.info.Uses[x].(type) {
	case *types.Const:
		v, err := e.constant(x, o)
		return v, true, err
	case *types.Var:
		if o.IsField() {
			return "", false, nil
		}
		if _, ok := e.opts.Scope[o.Name()]; ok {
			return expr.Expression(o.Name()), true, nil
		}
		if o.Pkg() != nil && o.Parent() != o.Pkg().Scope() {
			return "", true, e.diagnose(x, "identifier", "unbound local variable "+o.Name())
		}
	}
	return "", false, nil
}

// constant lowers a constant of basic kind to a literal expression.
func (e *extractor) constant(n ast.Node, c *types.Const) (expr.Expression, error) {
	if _, ok := types.Unalias(c.Type()).Underlying().(*types.Basic); !ok {
		return "", e.diagnose(n, "constant", "unsupported constant type "+c.Type().String())
	}
	v := c.Val()
	switch v.Kind() {
	case constant.Bool:
		return expr.Expression(strconv.FormatBool(constant.BoolVal(v))), nil
	case constant.String:
		return expr.Expression(strconv.Quote(constant.StringVal(v))), nil
	case constant.Int:
		if i, exact := constant.Int64Val(v); exact {
			return expr.Expression(strconv.FormatInt(i, 10)), nil
		}
	}
	return "", e.diagnose(n, "constant", "unsupported constant value "+v.ExactString())
}

// Package paths of controller-runtime: its root package aliases functions
// of its subpackages as package variables, and controllerutil declares the
// owner reference helpers.
const (
	runtimePackage        = "sigs.k8s.io/controller-runtime"
	controllerutilPackage = "sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

// funcAliases resolves a package variable that holds another package's
// function, such as ctrl.SetControllerReference, to that function.
// go/types sees the variable and not its initializer, so the table lists
// the entries of controller-runtime's alias.go that the frontend
// summarizes.
var funcAliases = map[Callee]Callee{
	{Package: runtimePackage, Method: "SetControllerReference"}: {Package: controllerutilPackage, Method: "SetControllerReference"},
	{Package: runtimePackage, Method: "CreateOrUpdate"}:         {Package: controllerutilPackage, Method: "CreateOrUpdate"},
	{Package: runtimePackage, Method: "CreateOrPatch"}:          {Package: controllerutilPackage, Method: "CreateOrPatch"},
	{Package: runtimePackage, Method: "LoggerFrom"}:             {Package: runtimeLogging, Method: "FromContext"},
}

// aliasOf resolves a package-level variable through funcAliases.
func aliasOf(obj types.Object) (Callee, bool) {
	v, ok := obj.(*types.Var)
	if !ok || v.Pkg() == nil || v.Parent() != v.Pkg().Scope() {
		return Callee{}, false
	}
	c, ok := funcAliases[Callee{Package: v.Pkg().Path(), Method: v.Name()}]
	return c, ok
}

// FieldPath resolves a field selection rooted at a variable, such as
// obj.Spec.Name, to the variable's name and the JSON path of the selection
// (see jsonPath). It reports an error for any other expression.
func FieldPath(info *types.Info, x ast.Expr) (root string, path []string, err error) {
	return FieldPathWith(info, nil, x)
}

// FieldPathWith is FieldPath with aliases (see Options.Aliases): a selection
// the map names is the object local it holds, so the path continues from
// that local.
func FieldPathWith(info *types.Info, aliases map[string]string, x ast.Expr) (root string, path []string, err error) {
	var hops []*ast.SelectorExpr
	n := x
	alias := ""
	for {
		s, ok := ast.Unparen(n).(*ast.SelectorExpr)
		if !ok {
			break
		}
		if local, ok := aliases[Code(s)]; ok {
			alias = local
			break
		}
		sel, ok := info.Selections[s]
		if !ok || sel.Kind() != types.FieldVal {
			return "", nil, fmt.Errorf("%s is not a field selection", Code(s))
		}
		hops = append(hops, s)
		n = s.X
	}
	for i := len(hops) - 1; i >= 0; i-- {
		segment, err := jsonPath(info.Selections[hops[i]])
		if err != nil {
			return "", nil, err
		}
		path = append(path, segment...)
	}
	if alias != "" {
		return alias, path, nil
	}
	id, ok := ast.Unparen(n).(*ast.Ident)
	if !ok {
		return "", nil, fmt.Errorf("%s is not rooted at a variable", Code(x))
	}
	if _, ok := info.Uses[id].(*types.Var); !ok {
		return "", nil, fmt.Errorf("%s is not rooted at a variable", Code(x))
	}
	return id.Name, path, nil
}
