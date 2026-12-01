package main

import (
	"fmt"
	"go/ast"

	"github.com/phoban01/generative-architecture/pkg/abstraction"
	"github.com/phoban01/generative-architecture/pkg/goflow"
	"github.com/phoban01/generative-architecture/pkg/summaries"
)

// shapePausedCondition is the shape of the Cluster API pause check,
// paused.EnsurePausedCondition(ctx, c, cluster, obj) (ADR-0015).
const shapePausedCondition = summaries.ShapePausedCondition

// pausedPath is the Cluster field the pause check reads, and
// pausedConditionPath the condition it keeps on the object.
var (
	pausedPath          = []string{"spec", "paused"}
	pausedConditionPath = []string{"status", "conditions", "Paused"}
)

// pausedCondition summarizes isPaused, changed, err := check(ctx, c,
// cluster, obj) through the pausedCondition summary: $paused is the
// cluster local's spec.paused, $condition the object's Paused condition as
// stored and $conditionLocal the object local's copy, and the two bool
// results are abstraction locals the assignment names.
func (x *extraction) pausedCondition(c goflow.Callee, call *ast.CallExpr, e clientEffect) (goflow.Node, error) {
	if len(call.Args) != 4 {
		return goflow.Node{}, fmt.Errorf("%s: expected (ctx, client, cluster, object), got %d arguments", c, len(call.Args))
	}
	cluster, clusterResource, err := x.local(call.Args[2])
	if err != nil {
		return goflow.Node{}, fmt.Errorf("%s: cluster: %v", c, err)
	}
	local, r, err := x.local(call.Args[3])
	if err != nil {
		return goflow.Node{}, fmt.Errorf("%s: object: %v", c, err)
	}
	paused, ok := fieldAt(clusterResource, pausedPath)
	if !ok {
		return goflow.Node{}, fmt.Errorf("%s: the abstraction selects no spec.paused on %s", c, clusterResource.GVK.Kind)
	}
	condition, ok := fieldAt(r, pausedConditionPath)
	if !ok {
		return goflow.Node{}, fmt.Errorf("%s: the abstraction selects no status.conditions.Paused on %s", c, r.GVK.Kind)
	}
	object, err := x.readInto(local)
	if err != nil {
		return goflow.Node{}, err
	}
	var results []string
	ast.Inspect(x.body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Rhs) != 1 || assign.Rhs[0] != call {
			return true
		}
		for _, lhs := range assign.Lhs {
			if id, ok := lhs.(*ast.Ident); ok {
				results = append(results, id.Name)
			} else {
				results = append(results, "")
			}
		}
		return false
	})
	if len(results) != 3 || results[0] == "" || results[0] == "_" || results[1] == "" || results[1] == "_" {
		return goflow.Node{}, fmt.Errorf("%s: the pause check must assign its results, isPaused, changed, err := ...", c)
	}
	version := abstraction.VariableName(r.GVK.Kind, object, versionPath)
	b := map[string]string{
		"$exists":          abstraction.ExistsVariable(r.GVK.Kind, object),
		"$paused":          x.localVariable(cluster, paused),
		"$condition":       abstraction.FieldVariable(r.GVK.Kind, object, condition),
		"$conditionLocal":  x.localVariable(local, condition),
		"$resourceVersion": version,
		"$snapshotVersion": x.localVariable(local, abstraction.Field{Path: versionPath}),
		"$isPaused":        results[0],
		"$changed":         results[1],
	}
	return goflow.Node{Kind: shapePausedCondition, Effect: e.Effect, Consistency: e.Consistency, Bindings: b}, nil
}

// fieldAt returns the field of r at the JSON path.
func fieldAt(r abstraction.Resource, path []string) (abstraction.Field, bool) {
	for _, f := range r.Fields {
		if abstraction.PathKey(abstraction.JSONPath(f.Path)) == abstraction.PathKey(path) {
			return f, true
		}
	}
	return abstraction.Field{}, false
}
