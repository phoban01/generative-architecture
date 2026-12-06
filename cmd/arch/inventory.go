package main

import (
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/phoban01/generative-architecture/pkg/abstraction"
	"github.com/phoban01/generative-architecture/pkg/catalog"
	"github.com/phoban01/generative-architecture/pkg/expr"
	"github.com/phoban01/generative-architecture/pkg/goflow"
	"github.com/phoban01/generative-architecture/pkg/ir"
	"github.com/phoban01/generative-architecture/pkg/project"
	"github.com/phoban01/generative-architecture/pkg/report"
)

// This file reads a reconciler's Reconcile method for arch extract and
// arch support (ADR-0008). It runs the typed frontend with the built-in
// summaries and needs no abstraction and no controller declaration, so
// the support report lists every construct the frontend cannot read
// before the author writes either document. It binds no model variable;
// arch generate extracts again with the bindings.

// clientPackage declares the controller-runtime client interfaces.
const clientPackage = "sigs.k8s.io/controller-runtime/pkg/client"

// clientOperations maps every client method to its operation key. The
// inventory reads them all; arch generate binds only some.
var clientOperations = map[string]string{
	"Get":    ir.OpGet,
	"List":   ir.OpList,
	"Create": ir.OpCreate,
	"Update": ir.OpUpdate,
	"Patch":  ir.OpPatch,
	"Delete": ir.OpDelete,
}

// inventory holds what a scan of the Reconcile body found: a model symbol
// for every object field of basic type, the map keys the body names and
// where each field first appears.
type inventory struct {
	fset  *token.FileSet
	file  string // relative to the module root
	scope map[string]expr.Symbol
	// keys lists the map keys the body names under a map field.
	keys map[string][]string
	info *types.Info
	pkg  *packages.Package
	// first is the first appearance of each field symbol, and names its
	// name as root.json.path.
	first map[string]token.Pos
	names map[string]string
	// selected marks the symbols the abstraction selects. Nil without an
	// abstraction.
	selected map[string]bool
	// unresolved collects the fields the frontend lowered without a
	// selection, by symbol.
	unresolved map[string]bool
	// shapes are the helpers the declaration gives a shape, by callee;
	// objects marks their result locals and ownerRoots the owned local an
	// owner read takes its owner from (ADR-0015).
	shapes     map[goflow.Callee]clientEffect
	objects    map[string]bool
	ownerRoots map[string]string
	body       *ast.BlockStmt
}

// extractReconcile runs the typed frontend over the Reconcile method of l
// (loaded for c). The program is nil when the frontend reports a
// diagnostic. Diagnostics, and failures the frontend cannot locate, are
// returned as unsupported items; fields lowered without a selection are
// returned as unresolved items.
//
// Every object field of basic type that the body reads or writes is a
// model symbol. Without an abstraction each of them is unresolved, and so
// is each field a node writes without a model value. With an abstraction
// the fields it selects on a local of an abstracted resource resolve, and
// the map keys it selects complete each map literal; any other field is
// unresolved.
func extractReconcile(root string, c ir.Controller, l goflow.Loaded, abs *abstraction.Abstraction, decl *project.Controller, cat *catalog.Catalog, external map[goflow.Callee]ir.Effect) (*goflow.Program, []report.Item, []report.Item) {
	inv := &inventory{
		fset: l.Package.Fset, info: l.Package.TypesInfo, pkg: l.Package, file: relative(root, l.Path), body: l.Func.Body,
		scope: map[string]expr.Symbol{}, keys: map[string][]string{},
		first: map[string]token.Pos{}, names: map[string]string{}, unresolved: map[string]bool{}, shapes: map[goflow.Callee]clientEffect{}, objects: map[string]bool{}, ownerRoots: map[string]string{},
	}
	inv.scan(l.Package.TypesInfo, l.Func.Body)
	if abs != nil {
		inv.selectFields(l.Package.TypesInfo, l.Func.Body, *abs, cat)
		// A declared abstraction local is the symbol of the Go local of the
		// same name, as in extractOptions.
		for _, local := range abs.Spec.Locals {
			inv.scope[local.Name] = expr.Symbol{Type: local.Type, Quint: local.Name}
		}
	}
	opts := goflow.Options{
		File:    l.Path,
		Scope:   inv.scope,
		Returns: []goflow.Return{{Zero: true, Requeue: true}, {Error: true}},
		Call:    inv.clientCall,
		Field:   inv.field,
		MapKeys: inv.mapKeys,
	}
	if abs != nil && decl != nil {
		// Declared choices and pure callees apply in the support pass too.
		bindings, pure, outside, err := declaredChoices(*abs, *decl, inv.scope)
		if err != nil {
			return nil, []report.Item{{Kind: "declaration", Construct: decl.Name, Reason: err.Error(), Location: report.Location{File: relative(root, l.Path)}}}, nil
		}
		opts.Bindings, opts.Pure, opts.Outside, opts.Logging = bindings, pure, outside, declaredLogging(*decl)
		opts.Aliases = decl.Aliases
		opts.External = external
		effects, err := clientEffects(*decl)
		if err != nil {
			return nil, []report.Item{{Kind: "declaration", Construct: decl.Name, Reason: err.Error(), Location: report.Location{File: relative(root, l.Path)}}}, nil
		}
		for callee, declared := range effects {
			if callee.Package != clientPackage {
				// A declared helper outside the client package: a shape, a
				// declared operation or a write on a declared object.
				inv.shapes[callee] = declared[0]
			}
			if project.Shapes[declared[0].Operation] || declared[0].Object != "" {
				inv.shapes[callee] = declared[0]
			}
		}
		// Owner reads are resolved before lowering, which runs last to first.
		ast.Inspect(l.Func.Body, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok || len(assign.Rhs) != 1 || len(assign.Lhs) == 0 {
				return true
			}
			call, ok := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			c, ok := goflow.ResolveCallee(inv.info, call)
			if _, shaped := inv.shapes[c]; !ok || !shaped {
				return true
			}
			if root, _, err := goflow.FieldPath(inv.info, call.Args[len(call.Args)-1]); err == nil {
				if id, ok := assign.Lhs[0].(*ast.Ident); ok {
					inv.objects[id.Name] = true
					inv.ownerRoots[id.Name] = root
				}
			}
			return true
		})
		opts.Objects = func(local string) bool { return inv.objects[local] }
		opts.NilLocal = func(local string) (expr.Expression, bool) {
			root, ok := inv.ownerRoots[local]
			if !ok {
				return "", false
			}
			v, ok := inv.field(root, ownerRefPath)
			return expr.Expression("(" + string(v) + ` != "")`), ok
		}
	}
	program, err := goflow.ExtractTyped(l, opts)
	if err != nil {
		if ds, ok := goflow.AsDiagnostics(err); ok {
			var out []report.Item
			for _, d := range ds {
				d.File = relative(root, d.File)
				out = append(out, d.Item())
			}
			return nil, out, inv.items(nil)
		}
		at := l.Package.Fset.Position(l.Func.Pos())
		return nil, []report.Item{{Kind: "reconcile", Construct: c.ID, Reason: err.Error(), Location: report.Location{File: relative(root, at.Filename), Line: at.Line}}}, nil
	}
	return program, nil, inv.items(program)
}

// clientCall summarizes a call of a controller-runtime client method by
// its operation, with no bindings. A method promoted through a client
// embedded in the reconciler has the reconciler as its receiver; it is
// read as a call through client.Client, which the kubebuilder scaffold
// embeds.
func (inv *inventory) clientCall(c goflow.Callee, call *ast.CallExpr, _ goflow.Convert) (goflow.Node, bool, error) {
	if e, ok := inv.shapes[c]; ok {
		// A shaped helper: its object result is an object local and, for an
		// owner read, the owned object is the one the last argument selects
		// from (ADR-0015).
		if len(call.Args) == 0 {
			return goflow.Node{Kind: e.Operation, Effect: e.Effect, Consistency: e.Consistency}, true, nil
		}
		if root, _, err := goflow.FieldPath(inv.info, call.Args[len(call.Args)-1]); err == nil {
			ast.Inspect(inv.body, func(n ast.Node) bool {
				assign, ok := n.(*ast.AssignStmt)
				if !ok || len(assign.Rhs) != 1 || assign.Rhs[0] != call || len(assign.Lhs) == 0 {
					return true
				}
				if id, ok := assign.Lhs[0].(*ast.Ident); ok {
					inv.objects[id.Name] = true
					inv.ownerRoots[id.Name] = root
				}
				return false
			})
		}
		return goflow.Node{Kind: e.Operation, Effect: e.Effect, Consistency: e.Consistency}, true, nil
	}
	if c.Package != clientPackage || c.Receiver == "" {
		return goflow.Node{}, false, nil
	}
	op, ok := clientOperations[c.Method]
	if !ok {
		return goflow.Node{}, false, nil
	}
	switch c.Receiver {
	case "SubResourceWriter", "StatusWriter":
		return goflow.Node{Kind: "status." + op, Effect: "status" + c.Method, Consistency: ir.ConsistencyDirect}, true, nil
	case "Reader", "Writer":
		return goflow.Node{Kind: op, Effect: strings.ToLower(c.Receiver) + c.Method, Consistency: ir.ConsistencyDirect}, true, nil
	}
	consistency := ir.ConsistencyDirect
	if op == ir.OpGet || op == ir.OpList {
		consistency = ir.ConsistencyCached
	}
	n := goflow.Node{Kind: op, Effect: "client" + c.Method, Consistency: consistency}
	if op == ir.OpList && len(call.Args) > 2 {
		options, err := inv.listOptions(call.Args[2:])
		if err != nil {
			return goflow.Node{}, false, err
		}
		n.Options = options
	}
	return n, true, nil
}

// listOptions records the options of a List call: client.InNamespace(x) as
// namespace and client.MatchingFields{k: v} as fieldSelector, both with
// their Go source. The namespace and the index selector decide which
// objects the reconciler sees, so dropping them would be a silent loss. Any
// other option is a located diagnostic.
func (inv *inventory) listOptions(args []ast.Expr) (map[string]string, error) {
	out := map[string]string{}
	for _, arg := range args {
		t := inv.info.TypeOf(arg)
		name := ""
		if t != nil {
			name = types.TypeString(t, nil)
		}
		switch name {
		case clientPackage + ".InNamespace":
			call, ok := ast.Unparen(arg).(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return nil, goflow.NewDiagnostic(inv.fset, arg, "option", "InNamespace must be a conversion of one expression")
			}
			out["namespace"] = goflow.Code(call.Args[0])
		case clientPackage + ".MatchingFields":
			lit, ok := ast.Unparen(arg).(*ast.CompositeLit)
			if !ok || len(lit.Elts) != 1 {
				return nil, goflow.NewDiagnostic(inv.fset, arg, "option", "MatchingFields must be a literal with one field")
			}
			kv, ok := lit.Elts[0].(*ast.KeyValueExpr)
			if !ok {
				return nil, goflow.NewDiagnostic(inv.fset, arg, "option", "MatchingFields must be a literal with one field")
			}
			out["fieldSelector"] = goflow.Code(kv.Key) + "=" + goflow.Code(kv.Value)
			// The replay registers the index on the fake client by its key, so
			// the key's constant value is kept beside its source.
			if value, ok := constantString(inv.info, nil, kv.Key); ok {
				out["indexKey"] = value
			}
		default:
			return nil, goflow.NewDiagnostic(inv.fset, arg, "option", "unsupported List option; only InNamespace and MatchingFields are recorded")
		}
	}
	return out, nil
}

// symbolOf names the model symbol of a field path on a variable. A path
// element that is not an identifier, such as the map key app.config/key,
// has every other character replaced by an underscore, so the symbol is a
// CEL and Quint identifier.
func symbolOf(root string, path []string) string {
	parts := make([]string, 0, len(path)+1)
	parts = append(parts, root)
	for _, p := range path {
		parts = append(parts, nonIdentifier.ReplaceAllString(p, "_"))
	}
	return strings.Join(parts, "_")
}

var nonIdentifier = regexp.MustCompile(`[^A-Za-z0-9_]+`)

// declare records a field of the body: a symbol when its type is basic,
// and where it first appears.
func (inv *inventory) declare(root string, path []string, t types.Type, at token.Pos) {
	typ, ok := basicModelType(t)
	if !ok {
		return
	}
	name := symbolOf(root, path)
	if _, seen := inv.scope[name]; !seen {
		inv.scope[name] = expr.Symbol{Type: typ, Quint: name}
		inv.first[name] = at
		inv.names[name] = root + "." + strings.Join(path, ".")
	}
}

// scan declares every field the body selects, every map entry it indexes
// by a constant key and every key of a map literal it assigns to a field.
func (inv *inventory) scan(info *types.Info, body *ast.BlockStmt) {
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if root, path, ok := selection(info, x); ok {
				inv.declare(root, path, info.TypeOf(x), x.Pos())
			}
		case *ast.IndexExpr:
			sel, ok := ast.Unparen(x.X).(*ast.SelectorExpr)
			if !ok {
				return true
			}
			m, ok := types.Unalias(info.TypeOf(sel)).Underlying().(*types.Map)
			tv, isConst := info.Types[x.Index]
			if !ok || !isConst || tv.Value == nil {
				return true
			}
			if root, path, ok := selection(info, sel); ok {
				key := strings.Trim(tv.Value.ExactString(), `"`)
				inv.declare(root, append(slices.Clone(path), key), m.Elem(), x.Pos())
			}
		case *ast.AssignStmt:
			if len(x.Lhs) != 1 || len(x.Rhs) != 1 {
				return true
			}
			sel, ok := ast.Unparen(x.Lhs[0]).(*ast.SelectorExpr)
			lit, isLit := ast.Unparen(x.Rhs[0]).(*ast.CompositeLit)
			if !ok || !isLit {
				return true
			}
			m, ok := types.Unalias(info.TypeOf(lit)).Underlying().(*types.Map)
			root, path, isField := selection(info, sel)
			if !ok || !isField {
				return true
			}
			for _, el := range lit.Elts {
				kv, ok := el.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				tv, ok := info.Types[kv.Key]
				if !ok || tv.Value == nil {
					continue
				}
				key := strings.Trim(tv.Value.ExactString(), `"`)
				name := symbolOf(root, append(slices.Clone(path), key))
				inv.declare(root, append(slices.Clone(path), key), m.Elem(), kv.Pos())
				if _, ok := inv.scope[name]; ok && !slices.Contains(inv.keys[symbolOf(root, path)], key) {
					inv.keys[symbolOf(root, path)] = append(inv.keys[symbolOf(root, path)], key)
				}
			}
		}
		return true
	})
}

// selectFields marks the fields the abstraction selects on each local
// whose type is an abstracted resource, and declares them with the
// abstraction's types.
func (inv *inventory) selectFields(info *types.Info, body *ast.BlockStmt, abs abstraction.Abstraction, cat *catalog.Catalog) {
	inv.selected = map[string]bool{}
	resources := map[ir.GVK]abstraction.Resource{}
	for _, r := range abs.Spec.Resources {
		resources[r.GVK] = r
	}
	x := &extraction{cat: cat, pkg: inv.pkg}
	// A loop element over objects of an abstracted resource is an identity
	// string (ADR-0011), as the generator declares it.
	ast.Inspect(body, func(n ast.Node) bool {
		rs, ok := n.(*ast.RangeStmt)
		if !ok {
			return true
		}
		id, ok := rs.Value.(*ast.Ident)
		if !ok || id.Name == "_" {
			return true
		}
		v, ok := info.Defs[id].(*types.Var)
		if !ok {
			return true
		}
		if gvk, ok, _ := x.resourceOf(v.Type()); ok {
			if _, ok := resources[gvk]; ok {
				inv.scope[id.Name] = expr.Symbol{Type: abstraction.TypeString, Quint: id.Name}
			}
		}
		return true
	})
	ast.Inspect(body, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		v, ok := info.Defs[id].(*types.Var)
		if !ok {
			return true
		}
		t := v.Type()
		if item, list := listItem(t); list {
			// A list local's Items are the model list of identities.
			if gvk, ok, _ := x.resourceOf(item); ok {
				if _, ok := resources[gvk]; ok {
					name := symbolOf(id.Name, []string{"items"})
					inv.scope[name] = expr.Symbol{Type: abstraction.TypeList, Quint: name}
					inv.selected[name] = true
				}
			}
			return true
		}
		gvk, ok, _ := x.resourceOf(t)
		if !ok {
			return true
		}
		r, ok := resources[gvk]
		if !ok {
			return true
		}
		for _, f := range r.Fields {
			path := abstraction.JSONPath(f.Path)
			name := symbolOf(id.Name, path)
			// A selected field keeps the abstraction's type and value domain even
			// when the body declared it first.
			{
				inv.scope[name] = expr.Symbol{Type: f.Type, Quint: name, Domain: r.Domain(f)}
			}
			inv.selected[name] = true
			if len(path) > 1 {
				parent := symbolOf(id.Name, path[:len(path)-1])
				if !slices.Contains(inv.keys[parent], path[len(path)-1]) {
					inv.keys[parent] = append(inv.keys[parent], path[len(path)-1])
				}
			}
		}
		return true
	})
}

// field maps every declared field to its symbol. A field the abstraction
// does not select is unresolved; without an abstraction, every field is.
func (inv *inventory) field(root string, path []string) (expr.Expression, bool) {
	name := symbolOf(root, path)
	if _, ok := inv.scope[name]; !ok {
		return "", false
	}
	if !inv.selected[name] {
		inv.unresolved[name] = true
	}
	return expr.Expression(name), true
}

// mapKeys lists the keys of a map field that the body names or the
// abstraction selects.
func (inv *inventory) mapKeys(root string, path []string) []string {
	return inv.keys[symbolOf(root, path)]
}

// items lists the unresolved fields, one per symbol at its first
// appearance. Without an abstraction, the fields a node of the program
// writes without a model value are unresolved too.
func (inv *inventory) items(program *goflow.Program) []report.Item {
	reason := "no abstraction selects this field"
	if inv.selected != nil {
		reason = "the abstraction does not select this field"
	}
	var out []report.Item
	for name := range inv.unresolved {
		out = append(out, report.Item{Kind: "field", Construct: inv.names[name], Reason: reason, Location: inv.at(inv.first[name])})
	}
	if program != nil && inv.selected == nil {
		seen := map[string]bool{}
		for _, n := range program.Nodes {
			for _, f := range n.Unmodelled {
				if !seen[f] {
					seen[f] = true
					out = append(out, report.Item{Kind: "field", Construct: f, Reason: "written without a model value; " + reason, Location: report.Location{File: inv.file, Line: n.Line}})
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Location.Line != out[j].Location.Line {
			return out[i].Location.Line < out[j].Location.Line
		}
		return out[i].Construct < out[j].Construct
	})
	return out
}

func (inv *inventory) at(pos token.Pos) report.Location {
	return report.Location{File: inv.file, Line: inv.fset.Position(pos).Line}
}

// basicModelType maps a Go type of basic kind to its model type.
func basicModelType(t types.Type) (string, bool) {
	if t == nil {
		return "", false
	}
	// A pointer to a basic type is an optional value of that type.
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	b, ok := types.Unalias(t).Underlying().(*types.Basic)
	switch {
	case !ok:
		return "", false
	case b.Info()&types.IsString != 0:
		return abstraction.TypeString, true
	case b.Info()&types.IsBoolean != 0:
		return abstraction.TypeBool, true
	case b.Info()&types.IsInteger != 0:
		return abstraction.TypeInt, true
	}
	return "", false
}

// selection returns the root variable and JSON path of a chain of field
// selections, following goflow's rules: tag names, and inlined embedded
// structs contribute nothing. It reports false for anything else.
func selection(info *types.Info, x *ast.SelectorExpr) (string, []string, bool) {
	var hops []*types.Selection
	var n ast.Expr = x
	for {
		s, ok := ast.Unparen(n).(*ast.SelectorExpr)
		if !ok {
			break
		}
		sel, ok := info.Selections[s]
		if !ok || sel.Kind() != types.FieldVal {
			return "", nil, false
		}
		hops = append(hops, sel)
		n = s.X
	}
	root, ok := ast.Unparen(n).(*ast.Ident)
	if !ok {
		return "", nil, false
	}
	if _, ok := info.Uses[root].(*types.Var); !ok {
		return "", nil, false
	}
	var path []string
	for i := len(hops) - 1; i >= 0; i-- {
		segment, ok := selectionPath(hops[i])
		if !ok {
			return "", nil, false
		}
		path = append(path, segment...)
	}
	return root.Name, path, len(path) > 0
}

// selectionPath returns the JSON names along one field selection.
func selectionPath(sel *types.Selection) ([]string, bool) {
	t := sel.Recv()
	var path []string
	for _, i := range sel.Index() {
		if p, ok := types.Unalias(t).(*types.Pointer); ok {
			t = p.Elem()
		}
		st, ok := t.Underlying().(*types.Struct)
		if !ok {
			return nil, false
		}
		f := st.Field(i)
		if !f.Exported() {
			return nil, false
		}
		tag := strings.Split(reflect.StructTag(st.Tag(i)).Get("json"), ",")
		switch name := tag[0]; {
		case name == "-":
			return nil, false
		case name == "" && (f.Embedded() || slices.Contains(tag[1:], "inline")):
		case name == "":
			path = append(path, f.Name())
		default:
			path = append(path, name)
		}
		t = f.Type()
	}
	return path, true
}

// sibling finds another method of the receiver in the package of l, so
// one load serves Reconcile and SetupWithManager.
func sibling(l goflow.Loaded, receiver, method string) (goflow.Loaded, bool) {
	for _, f := range l.Package.Syntax {
		if fn := goflow.FindMethod(f, receiver, method); fn != nil {
			return goflow.Loaded{Package: l.Package, File: f, Func: fn, Path: l.Package.Fset.Position(fn.Pos()).Filename}, true
		}
	}
	return goflow.Loaded{}, false
}
