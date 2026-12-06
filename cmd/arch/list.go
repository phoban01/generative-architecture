package main

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"sort"
	"strconv"
	"strings"

	"github.com/phoban01/generative-architecture/pkg/abstraction"
	"github.com/phoban01/generative-architecture/pkg/expr"
	"github.com/phoban01/generative-architecture/pkg/goflow"
	"github.com/phoban01/generative-architecture/pkg/ir"
	"github.com/phoban01/generative-architecture/pkg/project"
)

// A List call fills a list local (ADR-0011). The Go local is a list type
// such as *corev1.ConfigMapList; its Items field is the model's list of
// the identities of the listed objects, the symbol <local>_items. The
// summary binds $items to that symbol and $catalog to the identities of
// the abstracted objects that exist and match the call's options, in the
// order the abstraction declares them.

// listSymbol is the model symbol of the Items of a list local.
func listSymbol(local string) string { return local + "_items" }

// listItem returns the element type of a Kubernetes list type: a struct
// (or pointer to one) with an Items field of slice type. It reports false
// for any other type.
func listItem(t types.Type) (types.Type, bool) {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	st, ok := types.Unalias(t).Underlying().(*types.Struct)
	if !ok {
		return nil, false
	}
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if f.Name() != "Items" {
			continue
		}
		s, ok := types.Unalias(f.Type()).Underlying().(*types.Slice)
		if !ok {
			return nil, false
		}
		return s.Elem(), true
	}
	return nil, false
}

// keyObject is the abstracted object the controller's key addresses.
func (x *extraction) keyObject() (abstraction.Resource, abstraction.Object, bool) {
	for _, r := range x.resource {
		for _, o := range r.Objects {
			if o.ID == x.decl.Key {
				return r, o, true
			}
		}
	}
	return abstraction.Resource{}, abstraction.Object{}, false
}

// requestField reports the field of the reconcile request that v selects,
// Name or Namespace, through any embedding.
func (x *extraction) requestField(v ast.Expr) (string, bool) {
	sel, ok := ast.Unparen(v).(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	s, ok := x.info.Selections[sel]
	if !ok || s.Kind() != types.FieldVal {
		return "", false
	}
	root := sel.X
	for {
		inner, ok := ast.Unparen(root).(*ast.SelectorExpr)
		if !ok {
			break
		}
		root = inner.X
	}
	id, ok := ast.Unparen(root).(*ast.Ident)
	if !ok {
		return "", false
	}
	obj, ok := x.info.Uses[id].(*types.Var)
	if !ok {
		return "", false
	}
	if n, ok := types.Unalias(obj.Type()).(*types.Named); !ok || n.Obj().Pkg() == nil || n.Obj().Pkg().Path()+"."+n.Obj().Name() != requestType {
		return "", false
	}
	name := s.Obj().Name()
	if name != "Name" && name != "Namespace" {
		return "", false
	}
	return name, true
}

// requestType is the type of the reconcile request.
const requestType = "sigs.k8s.io/controller-runtime/pkg/reconcile.Request"

// listCall binds a List call of the list local to the summary: $items to
// the local's list symbol and $catalog to the existing objects of r that
// the options keep. InNamespace keeps the objects of a namespace the
// abstraction fixes: a constant, the request's namespace (the key
// object's) or a field of an object local. MatchingFields with the
// request's name keeps every object of a resource whose owner reference
// targets the key's kind: the model's objects of that kind are the
// controller's own. Any other option is an error.
func (x *extraction) listCall(c goflow.Callee, call *ast.CallExpr, local string, r abstraction.Resource, e clientEffect) (goflow.Node, error) {
	namespace := ""
	indexKey := ""
	for _, arg := range call.Args[2:] {
		t := x.info.TypeOf(arg)
		name := ""
		if t != nil {
			name = types.TypeString(t, nil)
		}
		switch name {
		case clientPackage + ".InNamespace":
			conv, ok := ast.Unparen(arg).(*ast.CallExpr)
			if !ok || len(conv.Args) != 1 {
				return goflow.Node{}, fmt.Errorf("%s: InNamespace must be a conversion of one expression", c)
			}
			v, err := x.keyValue(conv.Args[0])
			if err != nil {
				return goflow.Node{}, fmt.Errorf("%s: InNamespace: %v", c, err)
			}
			namespace = v
		case clientPackage + ".MatchingFields":
			lit, ok := ast.Unparen(arg).(*ast.CompositeLit)
			if !ok || len(lit.Elts) != 1 {
				return goflow.Node{}, fmt.Errorf("%s: MatchingFields must be a literal with one field", c)
			}
			kv, ok := lit.Elts[0].(*ast.KeyValueExpr)
			if !ok {
				return goflow.Node{}, fmt.Errorf("%s: MatchingFields must be a literal with one field", c)
			}
			if field, ok := x.requestField(kv.Value); !ok || field != "Name" {
				return goflow.Node{}, fmt.Errorf("%s: MatchingFields selects on %s; only an index on the request's name, an owner index, is supported", c, goflow.Code(kv.Value))
			}
			keyResource, _, ok := x.keyObject()
			if !ok {
				return goflow.Node{}, fmt.Errorf("%s: the controller's key is not an abstracted object", c)
			}
			owned := false
			for _, ref := range r.References {
				if ref.Owner && ref.TargetGVK == keyResource.GVK {
					owned = true
				}
			}
			if !owned {
				return goflow.Node{}, fmt.Errorf("%s: MatchingFields indexes %s by the request's name, but the abstraction declares no owner reference from %s to %s", c, r.GVK.Kind, r.GVK.Kind, keyResource.GVK.Kind)
			}
			// The replay registers the index on its client by the key the
			// controller registers at setup, so the key's constant value is
			// recorded beside the node (ADR-0016).
			value, ok := constantString(x.info, x.pkg.Syntax, kv.Key)
			if !ok {
				return goflow.Node{}, fmt.Errorf("%s: MatchingFields key %s must be a string constant, the index the controller registers", c, goflow.Code(kv.Key))
			}
			indexKey = value
		default:
			return goflow.Node{}, fmt.Errorf("%s: unsupported List option %s; only InNamespace and MatchingFields are supported", c, goflow.Code(arg))
		}
	}
	parts := []string{}
	for _, o := range r.Objects {
		if namespace != "" && o.Namespace != namespace {
			continue
		}
		parts = append(parts, "("+abstraction.ExistsVariable(r.GVK.Kind, o.ID)+" ? ["+strconv.Quote(o.ID)+"] : [])")
	}
	catalog := "[]"
	if len(parts) > 0 {
		catalog = strings.Join(parts, " + ")
	}
	b := map[string]string{"$items": listSymbol(local), "$catalog": catalog, "$resource": r.GVK.Kind}
	var options map[string]string
	if namespace != "" || indexKey != "" {
		options = map[string]string{}
	}
	if namespace != "" {
		options["namespace"] = namespace
	}
	if indexKey != "" {
		options["indexKey"] = indexKey
	}
	return goflow.Node{Kind: ir.OpList, Effect: e.Effect, Consistency: e.Consistency, Bindings: b, Options: options}, nil
}

// declaredChoices builds the frontend's expression bindings, pure callees
// and outside statements from a controller declaration (ADR-0012,
// ADR-0013); every result expression must compile in scope. A choice binds
// the Go
// expression's text to an abstraction local the environment chooses; the
// local must be declared with choosable values.
func declaredChoices(abs abstraction.Abstraction, decl project.Controller, scope map[string]expr.Symbol) (map[string]expr.Expression, map[goflow.Callee]bool, map[string]goflow.OutsideStatement, error) {
	var bindings map[string]expr.Expression
	for _, expression := range sortedKeys(decl.Choices) {
		local := decl.Choices[expression]
		if _, ok := abs.ChoiceValues(local); !ok {
			return nil, nil, nil, fmt.Errorf("controller %s: choice %q maps to %s, which is not an abstraction local with choosable values (a bool, or a local with values)", decl.Name, expression, local)
		}
		if bindings == nil {
			bindings = map[string]expr.Expression{}
		}
		bindings[expression] = expr.Expression(local)
	}
	var pure map[goflow.Callee]bool
	for _, symbol := range decl.Pure {
		pkg, receiver, method, err := project.PureSymbol(symbol)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("controller %s: %w", decl.Name, err)
		}
		if pure == nil {
			pure = map[goflow.Callee]bool{}
		}
		pure[goflow.Callee{Package: pkg, Receiver: receiver, Method: method}] = true
	}
	var outside map[string]goflow.OutsideStatement
	for _, o := range decl.Outside {
		results := map[string]expr.Expression{}
		for local, value := range o.Results {
			if _, err := (expr.Compiler{}).Compile(expr.Expression(value), scope, ""); err != nil {
				return nil, nil, nil, fmt.Errorf("controller %s: outside statement %q: result %s is bound to %q, which is not a model expression: %v", decl.Name, o.Statement, local, value, err)
			}
			results[local] = expr.Expression(value)
		}
		if outside == nil {
			outside = map[string]goflow.OutsideStatement{}
		}
		outside[o.Statement] = goflow.OutsideStatement{Results: results}
	}
	return bindings, pure, outside, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// declareElement records the value variable of a range loop whose Go type
// is an abstracted resource: a loop element, an identity of that resource
// (ADR-0011). Its scope symbol is a string over the resource's object ids.
// It reports false when the type is a resource the abstraction does not
// select, after recording the diagnostic in x.declareErr.
func (x *extraction) declareElement(id *ast.Ident, scope map[string]expr.Symbol) bool {
	obj, ok := x.info.Defs[id].(*types.Var)
	if !ok {
		return true
	}
	gvk, ok, err := x.resourceOf(obj.Type())
	if err != nil || !ok {
		return true
	}
	r, ok := x.resource[gvk]
	if !ok {
		return true
	}
	x.elements[id.Name] = r
	ids := make([]string, 0, len(r.Objects))
	for _, o := range r.Objects {
		ids = append(ids, o.ID)
	}
	scope[id.Name] = expr.Symbol{Type: abstraction.TypeString, Quint: id.Name, Domain: ids}
	return true
}

// elementField reads a selected field through a loop element: a choice
// over the resource's objects, the element's identity selecting the
// object's variable, with the field's zero value when none matches.
func (x *extraction) elementField(root string, r abstraction.Resource, fieldPath []string) (expr.Expression, bool) {
	for _, f := range r.Fields {
		if abstraction.PathKey(fieldPath) != abstraction.PathKey(abstraction.JSONPath(f.Path)) {
			continue
		}
		v := abstraction.Initial(f.Type)
		for i := len(r.Objects) - 1; i >= 0; i-- {
			o := r.Objects[i]
			v = "(" + root + " == " + strconv.Quote(o.ID) + " ? " + abstraction.FieldVariable(r.GVK.Kind, o.ID, f) + " : " + v + ")"
		}
		return expr.Expression(v), true
	}
	return "", false
}

// elementCall summarizes a client call on the loop element root for the
// object id. Only a delete addresses an object without reading or writing
// its fields through locals, so only a delete is supported.
func (x *extraction) elementCall(c goflow.Callee, call *ast.CallExpr, root, id string, _ goflow.Convert) (goflow.Node, bool, error) {
	declared, ok := x.lookupEffects(c)
	if !ok {
		return goflow.Node{}, false, nil
	}
	r, ok := x.elements[root]
	if !ok {
		return goflow.Node{}, false, fmt.Errorf("%s: %s is not a loop element", c, root)
	}
	e, ok := effectFor(declared, r.GVK.Kind)
	if !ok {
		return goflow.Node{}, false, fmt.Errorf("%s is called with a %s, but no effect is declared for that kind", c, r.GVK.Kind)
	}
	if _, declared := x.locals[root]; e.Operation == ir.OpCreate && declared {
		// An object local bound to an identity by an outside statement is
		// created with its own field locals (ADR-0013).
		n, err := x.bindings(c, e, r, id, root)
		return n, err == nil, err
	}
	if e.Operation != ir.OpDelete {
		return goflow.Node{}, false, fmt.Errorf("%s: only a delete is supported on the loop element %s; a %s needs the object's fields as locals", c, root, e.Operation)
	}
	n, err := x.bindings(c, e, r, id, root)
	return n, err == nil, err
}

// choiceObjects lists the objects of r that the values of the choice local
// named guard select: each value is a quoted object id. It reports false
// when guard is not such a local, so the caller fans out over every object.
func (x *extraction) choiceObjects(guard string, r abstraction.Resource) ([]string, bool) {
	values, ok := x.abs.ChoiceValues(guard)
	if !ok {
		return nil, false
	}
	var ids []string
	for _, v := range values {
		id, err := strconv.Unquote(v)
		if err != nil || !hasObject(r, id) {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}

// clientInterfaces are the controller-runtime client interfaces a method
// is declared on, by method, for a call promoted through an embedded
// client.Client: the frontend names such a callee by the embedding struct.
var clientInterfaces = map[string]string{
	"Get": "Reader", "List": "Reader",
	"Create": "Writer", "Update": "Writer", "Delete": "Writer", "Patch": "Writer", "DeleteAllOf": "Writer",
}

// lookupEffects finds the declared effects of a callee. A method promoted
// through an embedded client.Client is named by the embedding struct, so
// it also matches a declaration on client.Client or on the interface that
// declares the method.
func (x *extraction) lookupEffects(c goflow.Callee) ([]clientEffect, bool) {
	if declared, ok := x.effects[c]; ok {
		return declared, true
	}
	if c.Package != clientPackage {
		return nil, false
	}
	for _, receiver := range []string{"Client", clientInterfaces[c.Method]} {
		if receiver == "" {
			continue
		}
		if declared, ok := x.effects[goflow.Callee{Package: c.Package, Receiver: receiver, Method: c.Method}]; ok {
			return declared, true
		}
	}
	return nil, false
}

// declaredLogging returns the logging packages a controller declares, as
// the frontend reads them.
func declaredLogging(decl project.Controller) map[string]bool {
	if len(decl.Logging) == 0 {
		return nil
	}
	out := map[string]bool{}
	for _, pkg := range decl.Logging {
		out[pkg] = true
	}
	return out
}

// constantString resolves a string expression the controller fixes at
// build time: a literal, a named constant, or a package-level variable of
// files initialized with a literal and never assigned again, such as the
// index key of the kubebuilder tutorial.
func constantString(info *types.Info, files []*ast.File, e ast.Expr) (string, bool) {
	if tv, ok := info.Types[e]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
		return constant.StringVal(tv.Value), true
	}
	id, ok := ast.Unparen(e).(*ast.Ident)
	if !ok {
		return "", false
	}
	switch obj := info.ObjectOf(id).(type) {
	case *types.Const:
		if obj.Val().Kind() == constant.String {
			return constant.StringVal(obj.Val()), true
		}
	case *types.Var:
		if obj.Parent() != obj.Pkg().Scope() {
			return "", false
		}
		value, assigned := "", 0
		for _, file := range files {
			ast.Inspect(file, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.ValueSpec:
					for i, name := range x.Names {
						if info.Defs[name] != obj || i >= len(x.Values) {
							continue
						}
						if tv, ok := info.Types[x.Values[i]]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
							value = constant.StringVal(tv.Value)
						}
					}
				case *ast.AssignStmt:
					for _, lhs := range x.Lhs {
						if l, ok := ast.Unparen(lhs).(*ast.Ident); ok && info.Uses[l] == obj {
							assigned++
						}
					}
				}
				return true
			})
		}
		if value != "" && assigned == 0 {
			return value, true
		}
	}
	return "", false
}
