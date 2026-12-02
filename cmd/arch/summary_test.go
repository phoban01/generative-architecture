package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/ir"
	"github.com/phoban01/generative-architecture/pkg/model"
	"github.com/phoban01/generative-architecture/pkg/project"
	"github.com/phoban01/generative-architecture/pkg/report"
)

// The summary of a composed run prints the binding and protocol sections
// apart, after the counts line.
func TestSummaryPrintsBindingAndProtocolSections(t *testing.T) {
	v := report.Verification{Mode: report.ModeStrict, Traces: 2,
		Bindings:  []report.BindingResult{{Link: "a.out -> b.in", Status: report.BindingBound}},
		Protocols: []report.ProtocolResult{{Link: "a.out -> b.in", Protocol: "Handshake", Version: "v1", Properties: []string{"a_out__b_in_conforms"}}},
		Findings:  []report.Finding{{Category: report.CategorySafety, Property: "a_out__b_in_conforms", Message: "property a_out__b_in_conforms violated"}},
	}
	v.Conclude()
	var b strings.Builder
	summary(&b, "check", v)
	want := "check failed (strict mode): 2 traces, 0 transitions, 1 findings, 1 safety\n" +
		"bindings (connectivity only, not protocol conformance):\n" +
		"  a.out -> b.in: bound\n" +
		"protocols:\n" +
		"  a.out -> b.in: Handshake/v1 violated (a_out__b_in_conforms)\n"
	if b.String() != want {
		t.Fatalf("summary:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestViolatedProperty(t *testing.T) {
	violation := &model.PropertyViolation{Property: "boundedRetries", Event: "retry"}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{violation, "boundedRetries"},
		{fmt.Errorf("step 3: %w", violation), "boundedRetries"},
		{errors.New("property boundedRetries violated"), ""},
		{errors.New("evaluate guard: no such field"), ""},
	} {
		if got := violatedProperty(tc.err); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.err, got, tc.want)
		}
	}
}

// The assumptions of the boundaries a project document names enter the IR
// under the boundary's component name, and the report lists them from the
// IR.
func TestBoundaryAssumptionsOfReferenceSystem(t *testing.T) {
	p, err := project.Load("../../examples/refsystem/project.yaml")
	if err != nil {
		t.Fatal(err)
	}
	assumptions, err := boundaryAssumptions(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(assumptions) != 5 || assumptions[0].Component != "flux" || assumptions[0].ID != "flux/interval" || assumptions[0].Conformance != "documentation" || assumptions[4].ID != "flux/readyAfterApply" || assumptions[4].Evidence != ir.Assumed {
		t.Fatalf("assumptions %+v", assumptions)
	}
	if prov := assumptions[0].Provenance; prov.Module != "github.com/fluxcd/kustomize-controller" || prov.ModuleVersion == "" || prov.Source.File != "boundaries/flux/kustomization.yaml" || prov.Source.SHA256 == "" {
		t.Fatalf("provenance %+v", prov)
	}
	results := assumptionResults(ir.Document{Assumptions: assumptions})
	if len(results) != 5 || results[0].ID != "interval" || results[0].Component != "flux" || results[0].Reference == "" || results[4].Evidence != "assumed" || results[4].Conformance != "none" {
		t.Fatalf("results %+v", results)
	}
}
