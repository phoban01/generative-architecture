package adaptergen_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/adaptergen"
	"github.com/phoban01/generative-architecture/pkg/adaptergen/internal/fixture"
	"github.com/phoban01/generative-architecture/pkg/ir"
)

func boundaryEvents() []adaptergen.BoundaryEvent {
	return []adaptergen.BoundaryEvent{
		{Name: "readDatabase_found", Effect: "readDatabase", Outcome: "found"},
		{Name: "readDatabase_notFound", Effect: "readDatabase", Outcome: "notFound", Class: "notFound"},
		{Name: "readDatabase_error", Effect: "readDatabase", Outcome: "error", Class: "transient"},
		{Name: "readInstance_found", Effect: "readInstance", Outcome: "found"},
		{Name: "createInstance_created", Effect: "createInstance", Outcome: "created"},
		{Name: "createInstance_alreadyExists", Effect: "createInstance", Outcome: "alreadyExists", Class: "alreadyExists"},
	}
}

func TestGenerateBoundaryGating(t *testing.T) {
	targets := map[string]ir.ObjectRef{"readDatabase": {GVK: fixture.Database, Namespace: "demo", Name: "db-1"}}
	src, err := adaptergen.GenerateBoundaryGating(fixture.Package, fixture.Process(), boundaryEvents(), targets)
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "boundary_gating", src)
	p := typecheck(t, src)
	params, results := signature(t, p, "ApplyBoundary")
	wantParams := []string{"context.Context", "*github.com/phoban01/generative-architecture/pkg/effect.Gate", "string"}
	if !reflect.DeepEqual(params, wantParams) {
		t.Errorf("ApplyBoundary takes %v, want %v", params, wantParams)
	}
	if !reflect.DeepEqual(results, []string{"github.com/phoban01/generative-architecture/pkg/adaptergen/internal/typecheck.Boundary", "bool", "error"}) {
		t.Errorf("ApplyBoundary returns %v", results)
	}
	params, results = signature(t, p, "CompleteBoundary")
	if !reflect.DeepEqual(params, []string{"context.Context", "*github.com/phoban01/generative-architecture/pkg/effect.Boundary", "bool"}) || len(results) != 2 {
		t.Errorf("CompleteBoundary(%v) %v", params, results)
	}
	assertNoModelState(t, p)
	text := string(src)
	for _, want := range []string{
		`{Event: "readDatabase_error", Effect: "readDatabase", Outcome: "error", Inject: true},`,
		`{Event: "readDatabase_notFound", Effect: "readDatabase", Outcome: "notFound", Inject: false},`,
		`"readDatabase": {Namespace: "demo", Name: "db-1"},`,
		"case apierrors.IsNotFound(err):\n\t\t\treturn \"notFound\"",
		"case apierrors.IsAlreadyExists(err):\n\t\t\treturn \"alreadyExists\"",
		// An effect without a transient outcome classifies other errors as nothing.
		"case \"readInstance\":\n\t\tswitch {\n\t\tcase err == nil:\n\t\t\treturn \"found\"\n\t\t}\n\t\treturn \"\"",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("generated source lacks %q", want)
		}
	}
}

// An effect performed by two nodes has one set of outcomes; two events may
// name one outcome, as the actions of each node do.
func TestGenerateBoundaryGatingRepeatedEffect(t *testing.T) {
	p := fixture.Process()
	p.Nodes = append([]ir.Node(nil), p.Nodes...)
	p.Nodes[6].Effect = "readInstance"
	events := append(boundaryEvents()[:4], adaptergen.BoundaryEvent{Name: "readInstance_2_found", Effect: "readInstance", Outcome: "found"})
	src, err := adaptergen.GenerateBoundaryGating(fixture.Package, p, events, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(src), `Effect: "readInstance", Outcome: "found"`) != 2 || strings.Count(string(src), `case "readInstance":`) != 1 {
		t.Fatalf("generated source:\n%s", src)
	}
}

func TestGenerateBoundaryGatingRejects(t *testing.T) {
	db := ir.ObjectRef{GVK: fixture.Database, Namespace: "demo", Name: "db-1"}
	type mutation func(*ir.Process, *[]adaptergen.BoundaryEvent, map[string]ir.ObjectRef)
	for name, c := range map[string]struct {
		mutate mutation
		want   string
	}{
		"no events": {func(_ *ir.Process, e *[]adaptergen.BoundaryEvent, _ map[string]ir.ObjectRef) { *e = nil }, "at least one"},
		"unnamed":   {func(_ *ir.Process, e *[]adaptergen.BoundaryEvent, _ map[string]ir.ObjectRef) { (*e)[0].Name = "" }, "no name"},
		"duplicate name": {func(_ *ir.Process, e *[]adaptergen.BoundaryEvent, _ map[string]ir.ObjectRef) {
			(*e)[1].Name = "readDatabase_found"
		}, "declared twice"},
		"unknown effect": {func(_ *ir.Process, e *[]adaptergen.BoundaryEvent, _ map[string]ir.ObjectRef) {
			*e = append(*e, adaptergen.BoundaryEvent{Name: "x", Effect: "deleteDatabase", Outcome: "ok"})
		}, "not an effect"},
		"no outcome": {func(_ *ir.Process, e *[]adaptergen.BoundaryEvent, _ map[string]ir.ObjectRef) {
			(*e)[0].Outcome = ""
		}, "names no outcome"},
		"two success outcomes": {func(_ *ir.Process, e *[]adaptergen.BoundaryEvent, _ map[string]ir.ObjectRef) {
			*e = append(*e, adaptergen.BoundaryEvent{Name: "again", Effect: "readInstance", Outcome: "ok"})
		}, "two success outcomes"},
		"unknown class": {func(_ *ir.Process, e *[]adaptergen.BoundaryEvent, _ map[string]ir.ObjectRef) {
			(*e)[1].Class = "forbidden"
		}, "error class"},
		"no success event": {func(_ *ir.Process, e *[]adaptergen.BoundaryEvent, _ map[string]ir.ObjectRef) { *e = (*e)[:4] }, "no boundary event completes createInstance"},
		"unknown target": {func(_ *ir.Process, _ *[]adaptergen.BoundaryEvent, tg map[string]ir.ObjectRef) {
			tg["deleteDatabase"] = db
		}, "not an effect"},
		"unreachable effect": {func(p *ir.Process, _ *[]adaptergen.BoundaryEvent, _ map[string]ir.ObjectRef) {
			p.Nodes[3].Else = "n6"
		}, "unreachable"},
		"invalid process": {func(p *ir.Process, _ *[]adaptergen.BoundaryEvent, _ map[string]ir.ObjectRef) { p.Nodes[0].Effect = "" }, "names no effect"},
	} {
		p := fixture.Process()
		p.Nodes = append([]ir.Node(nil), p.Nodes...)
		events := boundaryEvents()
		targets := map[string]ir.ObjectRef{}
		c.mutate(&p, &events, targets)
		_, err := adaptergen.GenerateBoundaryGating(fixture.Package, p, events, targets)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error containing %q", name, err, c.want)
		}
	}
}

// A silent outcome names no result: the effect still needs a success event
// and the silent event is marked in the outcomes (ADR-0017). A boundary
// whose call names candidates checks every candidate.
func TestGenerateBoundaryGatingSilent(t *testing.T) {
	events := append(boundaryEvents(), adaptergen.BoundaryEvent{Name: "readDatabase_noOwner", Effect: "readDatabase", Outcome: "noOwner", Silent: true})
	src, err := adaptergen.GenerateBoundaryGating(fixture.Package, fixture.Process(), events, nil)
	if err != nil {
		t.Fatal(err)
	}
	typecheck(t, src)
	for _, want := range []string{
		`{Event: "readDatabase_noOwner", Effect: "readDatabase", Outcome: "noOwner", Inject: false, Silent: true},`,
		`func ClassifyBoundary(effectID string, err error) string`,
		"for _, d := range b.Call.Candidates {\n\t\tids = append(ids, d.ID)",
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("generated source lacks %q", want)
		}
	}
	bad := append(boundaryEvents(), adaptergen.BoundaryEvent{Name: "readDatabase_odd", Effect: "readDatabase", Outcome: "odd", Class: "notFound", Silent: true})
	if _, err := adaptergen.GenerateBoundaryGating(fixture.Package, fixture.Process(), bad, nil); err == nil || !strings.Contains(err.Error(), "is silent and has error class") {
		t.Fatalf("a silent error outcome must be refused, got %v", err)
	}
}
