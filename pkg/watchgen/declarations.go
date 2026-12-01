package watchgen

import (
	"fmt"
	"go/ast"
	"strings"

	"github.com/phoban01/generative-architecture/pkg/effect"
	"github.com/phoban01/generative-architecture/pkg/goflow"
)

// Declarations are the facts a controller declaration gives the watch
// extractor for the predicates and map functions it cannot read
// (ADR-0014). Both are keyed by the call: the qualified symbol of a package
// function, such as sigs.k8s.io/cluster-api/util/predicates.ResourceHasFilterLabel,
// or the function expression as gofmt prints it for a method of the
// receiver, such as r.requeueAWSClusterForUnpausedCluster.
//
// A predicate maps to a predicate summary: pass, a standard predicate such
// as generationChanged, or a composition of them. A map function maps to
// self (the object's own name), owner (the controlling owner of the primary
// kind) or field:<Go path> (a key named by a field of the object, such as
// field:Spec.InfrastructureRef.Name).
type Declarations struct {
	Predicates map[string]string
	Mappings   map[string]string
}

// key returns the declaration key of a call.
func (d Declarations) key(call *ast.CallExpr, qualified func(ast.Expr) string) string {
	if q := qualified(call.Fun); q != "" {
		return q
	}
	return goflow.Code(call.Fun)
}

// predicate returns the declared summary of a predicate call.
func (d Declarations) predicate(call *ast.CallExpr, qualified func(ast.Expr) string) (string, bool) {
	s, ok := d.Predicates[d.key(call, qualified)]
	return s, ok
}

// mapping returns the declared mapping of a map function call.
func (d Declarations) mapping(call *ast.CallExpr, qualified func(ast.Expr) string) (string, bool) {
	s, ok := d.Mappings[d.key(call, qualified)]
	return s, ok
}

// applyMapping sets the key mapping of rule from a declared mapping.
func applyMapping(rule *Rule, primary effect.Resource, hasPrimary bool, summary string) error {
	switch {
	case summary == "self":
		rule.Mapping, rule.NamePath = "self", []string{"Name"}
	case summary == "owner":
		if !hasPrimary {
			return fmt.Errorf("an owner mapping needs the primary For watch first")
		}
		owner := primary
		rule.Mapping, rule.NamePath, rule.OwnerKind, rule.Owner, rule.OnlyController = "owner", nil, owner.Kind, &owner, true
	case strings.HasPrefix(summary, "field:"):
		path := strings.Split(strings.TrimPrefix(summary, "field:"), ".")
		for _, p := range path {
			if p == "" {
				return fmt.Errorf("mapping %q: empty field path element", summary)
			}
		}
		rule.Mapping, rule.NamePath = "declared", path
	default:
		return fmt.Errorf("unsupported mapping %q; expected self, owner or field:<Go path>", summary)
	}
	return nil
}
