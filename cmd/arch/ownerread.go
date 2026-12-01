package main

import (
	"fmt"
	"go/ast"
	"strconv"

	"github.com/phoban01/generative-architecture/pkg/abstraction"
	"github.com/phoban01/generative-architecture/pkg/goflow"
	"github.com/phoban01/generative-architecture/pkg/ir"
	"github.com/phoban01/generative-architecture/pkg/summaries"
)

// shapeOwnerRead is the shape of a helper that reads the object the
// argument's owner reference names, such as cluster-api's
// util.GetOwnerCluster (ADR-0015).
const shapeOwnerRead = summaries.ShapeOwnerRead

// ownerRefPath is the field of the owned object that names its owner.
var ownerRefPath = []string{"metadata", "ownerReferences", "name"}

// ownerReadOf records one owner read, owner, err := helper(ctx, c,
// owned.ObjectMeta): the result local, the owned local, the owner object
// the result holds, the expression that says the owner is present, and the
// error of resolving it, reported at the call.
type ownerReadOf struct {
	result, root, object, present string
	target                        abstraction.Resource
	err                           error
}

// scanOwnerReads resolves every owner read in the body before lowering,
// because statements lower last to first: the result local's nil test and
// the writes through it come before the read.
func (x *extraction) scanOwnerReads() {
	ast.Inspect(x.body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Rhs) != 1 {
			return true
		}
		call, ok := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
		if !ok {
			return true
		}
		c, ok := goflow.ResolveCallee(x.info, call)
		if !ok {
			return true
		}
		declared, ok := x.lookupEffects(c)
		if !ok || declared[0].Operation != shapeOwnerRead {
			return true
		}
		o := x.resolveOwnerRead(c, call, assign)
		x.ownerReadCalls[call] = o
		if o.err == nil {
			x.ownerReads[o.result] = o
		}
		return true
	})
}

// resolveOwnerRead works out what an owner read reads. The owned object is
// the local the last argument selects from; the abstraction must select its
// metadata.ownerReferences.name with one value, the owner's name, and the
// owner is the object of the result's resource with that name.
func (x *extraction) resolveOwnerRead(c goflow.Callee, call *ast.CallExpr, assign *ast.AssignStmt) ownerReadOf {
	fail := func(format string, args ...any) ownerReadOf {
		return ownerReadOf{err: fmt.Errorf("%s: %s", c, fmt.Sprintf(format, args...))}
	}
	if len(call.Args) < 1 {
		return fail("unexpected arity")
	}
	root, path, err := goflow.FieldPath(x.info, call.Args[len(call.Args)-1])
	if err != nil {
		return fail("the last argument must select the owned object's metadata: %v", err)
	}
	if abstraction.PathKey(path) != "metadata" {
		return fail("the last argument selects %s.%s; expected the owned object's ObjectMeta", root, abstraction.PathKey(path))
	}
	owned, ok := x.locals[root]
	if !ok {
		return fail("%s is not an abstracted object local", root)
	}
	if len(assign.Lhs) != 2 {
		return fail("the owner read must assign its object result to a local, owner, err := ...")
	}
	resultID, ok := assign.Lhs[0].(*ast.Ident)
	if !ok || resultID.Name == "_" {
		return fail("the owner read must assign its object result to a local, owner, err := ...")
	}
	target, ok := x.locals[resultID.Name]
	if !ok {
		return fail("result %s is not an abstracted object local", resultID.Name)
	}
	var ownerName string
	var refField abstraction.Field
	found := false
	for _, f := range owned.Fields {
		if abstraction.PathKey(abstraction.JSONPath(f.Path)) != abstraction.PathKey(ownerRefPath) {
			continue
		}
		domain := owned.ValueDomains[f.Key()]
		if len(domain) != 1 {
			return fail("%s.metadata.ownerReferences.name has %d values in the abstraction; an owner read needs exactly one, the owner's name", root, len(domain))
		}
		if ownerName, err = strconv.Unquote(domain[0]); err != nil {
			return fail("owner name %s is not a string literal", domain[0])
		}
		refField, found = f, true
	}
	if !found {
		return fail("the abstraction selects no metadata.ownerReferences.name on %s; an owner read needs it with the owner's name as its one value", owned.GVK.Kind)
	}
	var owner string
	for _, o := range target.Objects {
		if o.Name == ownerName {
			owner = o.ID
		}
	}
	if owner == "" {
		return fail("no %s object is named %q, the owner %s names", target.GVK.Kind, ownerName, root)
	}
	return ownerReadOf{result: resultID.Name, root: root, object: owner, target: target, present: "(" + x.localVariable(root, refField) + ` != "")`}
}

// ownerRead summarizes an owner read as a cached get of the owner through
// the ownerRead summary, with $hasOwner bound to the owner reference being
// set.
func (x *extraction) ownerRead(c goflow.Callee, call *ast.CallExpr, e clientEffect) (goflow.Node, error) {
	o, ok := x.ownerReadCalls[call]
	if !ok {
		return goflow.Node{}, fmt.Errorf("%s: the owner read must assign its object result to a local, owner, err := ...", c)
	}
	if o.err != nil {
		return goflow.Node{}, o.err
	}
	n, err := x.bindings(c, clientEffect{Effect: e.Effect, Operation: ir.OpGet, Consistency: ir.ConsistencyCached}, o.target, o.object, o.result)
	if err != nil {
		return goflow.Node{}, err
	}
	n.Kind, n.Consistency = shapeOwnerRead, e.Consistency
	n.Bindings["$hasOwner"] = o.present
	return n, nil
}

// declaredWrite summarizes a call whose effect declaration names the object
// local it writes, such as a scope's Close patching the object the scope
// holds: the write addresses the object that local was read from.
func (x *extraction) declaredWrite(c goflow.Callee, e clientEffect) (goflow.Node, error) {
	r, ok := x.locals[e.Object]
	if !ok {
		return goflow.Node{}, fmt.Errorf("%s: declared object %s is not an abstracted object local", c, e.Object)
	}
	if e.Operation == ir.OpGet || e.Operation == ir.OpList {
		return goflow.Node{}, fmt.Errorf("%s: object names the local a write addresses; %s is a read", c, e.Operation)
	}
	object, err := x.readInto(e.Object)
	if err != nil {
		return goflow.Node{}, err
	}
	return x.bindings(c, e, r, object, e.Object)
}
