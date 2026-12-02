package goflow

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/expr"
)

// The deletion timestamp reads as the selected string field compared with
// its zero value, and a finalizer as the selected membership field:
// Contains reads it, Remove clears it as a statement, and Add in an if
// condition branches on its absence and sets it on the way in.
func TestDeletionTimestampAndFinalizers(t *testing.T) {
	fields := map[string]expr.Symbol{
		"cm.metadata.deletionTimestamp":                 {Type: "string", Quint: "cm_deleting"},
		"cm.metadata.finalizers.demo.example/finalizer": {Type: "bool", Quint: "cm_finalizer"},
	}
	opts := ownerOptions(fields)
	opts.Call = helperOptions().Call
	p, err := ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Finalize"), opts)
	if err != nil {
		t.Fatal(err)
	}
	var branches, assigns []string
	for _, n := range p.Nodes {
		switch n.Kind {
		case "branch":
			branches = append(branches, string(n.Expression))
		case "assign":
			for k, v := range n.Updates {
				assigns = append(assigns, k+"="+string(v))
			}
		}
	}
	for _, want := range []string{`!((cm_deleting == ""))`, "!(cm_finalizer)"} {
		if !contains(branches, want) {
			t.Errorf("branch %q missing in %v", want, branches)
		}
	}
	for _, want := range []string{"cm_finalizer=false", "cm_finalizer=true"} {
		if !contains(assigns, want) {
			t.Errorf("assign %q missing in %v", want, assigns)
		}
	}
	if got := kinds(p); got != "assign,assign,branch,branch,branch,get,get,return,return,return,return" {
		t.Fatalf("nodes %s", got)
	}
	// Without the finalizer field the use is an unmapped field.
	delete(fields, "cm.metadata.finalizers.demo.example/finalizer")
	_, err = ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Finalize"), opts)
	d, ok := AsDiagnostic(err)
	if !ok || d.Construct != "field" || !strings.Contains(d.Reason, "cm.metadata.finalizers.demo.example/finalizer") {
		t.Fatalf("got %v, want an unmapped finalizer field", err)
	}
}

// An error accumulator declared as a bool local starts false, grows by
// disjunction and is returned by NewAggregate.
func TestErrorAccumulator(t *testing.T) {
	opts := helperOptions()
	opts.Scope["allErrs"] = expr.Symbol{Type: "bool", Quint: "allErrs"}
	p, err := ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Aggregate"), opts)
	if err != nil {
		t.Fatal(err)
	}
	var assigns, branches, returned []string
	for _, n := range p.Nodes {
		switch n.Kind {
		case "assign":
			assigns = append(assigns, string(n.Updates["allErrs"]))
		case "branch":
			branches = append(branches, string(n.Expression))
		case "return":
			returned = append(returned, string(n.ReturnError))
		}
	}
	for _, want := range []string{"false", "(allErrs || true)", "(allErrs || err)"} {
		if !contains(assigns, want) {
			t.Errorf("assign %q missing in %v", want, assigns)
		}
	}
	if !contains(branches, "allErrs") || !contains(returned, "allErrs") {
		t.Fatalf("accumulator not read: branches %v returns %v", branches, returned)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// A key local built once from a types.NamespacedName literal adds no node;
// the read that uses it resolves the literal.
func TestKeyLocalAddsNoNode(t *testing.T) {
	opts := helperOptions()
	opts.Call = func(c Callee, call *ast.CallExpr, convert Convert) (Node, bool, error) {
		if c.Method == "fetch" {
			return Node{Kind: "get", Effect: "fetch"}, true, nil
		}
		return Node{}, false, nil
	}
	l := loadFixture(t, kubeFixtures, "Reconciler", "KeyLocal")
	p, err := ExtractTyped(l, opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(p); got != "get,return" {
		t.Fatalf("nodes %s, want the read and the return", got)
	}
	var found bool
	ast.Inspect(l.Func.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 3 {
			return true
		}
		id, ok := call.Args[1].(*ast.Ident)
		if !ok {
			return true
		}
		lit, ok := KeyLiteral(l.Package.TypesInfo, l.Func.Body, id)
		found = ok && lit != nil && len(lit.Elts) == 2
		return false
	})
	if !found {
		t.Fatal("the key literal was not found from its use")
	}
}

// A condition is the keyed bool field status.conditions.<Type>: the setters
// assign it, IsTrue reads it, and Get compared with nil reads its negation.
// The reason, severity and message arguments are not read.
func TestConditionsAreKeyedFields(t *testing.T) {
	fields := map[string]expr.Symbol{"cm.status.conditions.Ready": {Type: "bool", Quint: "cm_ready"}}
	opts := ownerOptions(fields)
	opts.Call = helperOptions().Call
	p, err := ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Conditions"), opts)
	if err != nil {
		t.Fatal(err)
	}
	var branches, assigns []string
	for _, n := range p.Nodes {
		switch n.Kind {
		case "branch":
			branches = append(branches, string(n.Expression))
		case "assign":
			assigns = append(assigns, string(n.Updates["cm_ready"]))
		}
	}
	for _, want := range []string{"!(cm_ready)"} {
		if !contains(branches, want) {
			t.Errorf("branch %q missing in %v", want, branches)
		}
	}
	if len(assigns) != 3 || !contains(assigns, "true") || !contains(assigns, "false") {
		t.Fatalf("assigns %v, want Unknown and False as false and True as true", assigns)
	}
	delete(fields, "cm.status.conditions.Ready")
	_, err = ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Conditions"), opts)
	d, ok := AsDiagnostic(err)
	if !ok || d.Construct != "field" || !strings.Contains(d.Reason, "cm.status.conditions.Ready") {
		t.Fatalf("got %v, want an unmapped condition field", err)
	}
}

// An aliased selection, s.CM, is the object local it holds: field reads and
// finalizer calls through it lower on that local (ADR-0015).
func TestAliasedSelectionIsTheLocal(t *testing.T) {
	fields := map[string]expr.Symbol{
		"cm.metadata.name": {Type: "string", Quint: "cm_name"},
		"cm.metadata.finalizers.demo.example/finalizer": {Type: "bool", Quint: "cm_finalizer"},
	}
	opts := ownerOptions(fields)
	opts.Call = helperOptions().Call
	if _, err := ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Scoped"), opts); err == nil {
		t.Fatal("a selection through an undeclared scope was accepted")
	}
	opts.Aliases = map[string]string{"s.CM": "cm"}
	p, err := ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Scoped"), opts)
	if err != nil {
		t.Fatal(err)
	}
	var branches, assigns []string
	for _, n := range p.Nodes {
		switch n.Kind {
		case "branch":
			branches = append(branches, string(n.Expression))
		case "assign":
			assigns = append(assigns, string(n.Updates["cm_finalizer"]))
		}
	}
	if !contains(branches, `(cm_name == "")`) || !contains(assigns, "true") {
		t.Fatalf("branches %v assigns %v", branches, assigns)
	}
}

// A deferred function literal runs at every return after it: the named
// error result takes the return's error, the deferred body runs, and the
// return carries the named result (ADR-0015).
func TestDeferredBodyRunsAtEveryReturn(t *testing.T) {
	fields := map[string]expr.Symbol{"cm.metadata.name": {Type: "string", Quint: "cm_name"}}
	opts := ownerOptions(fields)
	opts.Call = helperOptions().Call
	p, err := ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Deferred"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(p); got != "assign,assign,assign,assign,branch,branch,branch,get,get,get,return,return" {
		t.Fatalf("nodes %s", got)
	}
	for _, n := range p.Nodes {
		if n.Kind == "return" && n.ReturnError != "reterr" {
			t.Fatalf("return carries %q, want the named result", n.ReturnError)
		}
	}
	_, err = ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "DeferredCall"), opts)
	d, ok := AsDiagnostic(err)
	if !ok || d.Construct != "defer" {
		t.Fatalf("got %v, want a defer diagnostic", err)
	}
}

// cm := s.CM names the aliased local and adds no node; binding the aliased
// selection to another name is a diagnostic.
func TestAliasAssignment(t *testing.T) {
	opts := helperOptions()
	opts.Aliases = map[string]string{"s.CM": "cm"}
	p, err := ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Rebound"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(p); got != "get,return" {
		t.Fatalf("nodes %s", got)
	}
	_, err = ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Renamed"), opts)
	d, ok := AsDiagnostic(err)
	if !ok || d.Construct != "alias" {
		t.Fatalf("got %v, want an alias diagnostic", err)
	}
}

// A block the model does not read, such as a loop over cloud state, is an
// outside statement that binds nothing (ADR-0013, ADR-0015).
func TestOutsideBlock(t *testing.T) {
	opts := helperOptions()
	loop := "for i := 0; i < 2; i++ {\n\tr.read(ctx, cm)\n}"
	opts.Outside = map[string]OutsideStatement{loop: {}}
	p, err := ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Looped"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(p); got != "get,return" {
		t.Fatalf("nodes %s, want the loop dropped", got)
	}
	opts.Outside = map[string]OutsideStatement{loop: {Results: map[string]expr.Expression{"i": "0"}}}
	if _, err := ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Looped"), opts); err == nil {
		t.Fatal("an outside block with results was accepted")
	}
}
