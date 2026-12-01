package goflow

import (
	"slices"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/expr"
)

func TestErrorIdiomsLowerToOutcomeSymbols(t *testing.T) {
	opts := fetchOptions()
	opts.Returns = []Return{{Type: "string"}, {Error: true}}
	p, err := ExtractTyped(loadFixture(t, "./pkg/goflow/testdata/typed", "Reconciler", "Ensure"), opts)
	if err != nil {
		t.Fatal(err)
	}
	notFound := p.Nodes[p.Nodes[p.Entry].Next]
	if notFound.Kind != "branch" || notFound.Expression != "err_notFound" {
		t.Fatalf("IsNotFound not lowered: %+v", notFound)
	}
	failed := p.Nodes[notFound.Else]
	if failed.Kind != "branch" || failed.Expression != "err" {
		t.Fatalf("err != nil not lowered: %+v", failed)
	}
	if p.Nodes[notFound.Next].Kind != "return" || p.Nodes[notFound.Next].Expression != `"absent"` {
		t.Fatalf("not-found branch body lost: %+v", p.Nodes[notFound.Next])
	}
	// Callers' Scope is not widened by the auto-declared symbol.
	if _, ok := opts.Scope["err_notFound"]; ok {
		t.Fatal("caller scope mutated")
	}

	p, err = ExtractTyped(loadFixture(t, "./pkg/goflow/testdata/typed", "Reconciler", "Create"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Nodes[p.Nodes[p.Entry].Next].Expression; got != "(err && !(err_alreadyExists))" {
		t.Fatalf("negated predicate not lowered: %s", got)
	}

	_, err = ExtractTyped(loadFixture(t, "./pkg/goflow/testdata/typed", "Reconciler", "Probe"), opts)
	d, ok := AsDiagnostic(err)
	if !ok || d.Construct != "error" || d.Source != "ctx.Err()" {
		t.Fatalf("predicate on an unsummarized error accepted: %v", err)
	}
}

// An error constructor in an error position is an error value: a new error
// is present (fmt.Errorf never returns nil, even with %w), a wrapper carries
// the error it wraps, and a join of nil with a summarized error is that
// error. A joined value no summary produced is
// a diagnostic.
func TestErrorConstructorsAreErrorValues(t *testing.T) {
	opts := helperOptions()
	opts.Scope["ready"] = expr.Symbol{Type: "bool", Quint: "ready"}
	p, err := ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "Fail"), opts)
	if err != nil {
		t.Fatal(err)
	}
	var returned []string
	for _, n := range p.Nodes {
		if n.Kind == "return" {
			returned = append(returned, string(n.ReturnError))
		}
	}
	slices.Sort(returned)
	if got := strings.Join(returned, ","); got != "err,true,true" {
		t.Fatalf("returned errors %s, want err,true,true", got)
	}
	_, err = ExtractTyped(loadFixture(t, kubeFixtures, "Reconciler", "JoinOpaque"), helperOptions())
	d, ok := AsDiagnostic(err)
	if !ok || d.Construct != "error" || !strings.Contains(d.Reason, "not a summarized error") {
		t.Fatalf("got %v, want a diagnostic on the joined value", err)
	}
}
