package ir

import (
	"reflect"
	"strings"
	"testing"
)

func sampleAssumption(id string) Assumption {
	return Assumption{
		ID: AssumptionID("flux", id), Component: "flux", Statement: "The controller requeues after spec.interval.",
		Evidence: Declared, Reference: "https://fluxcd.io/", Conformance: "documentation", ConformanceReference: "https://fluxcd.io/",
		Provenance: Provenance{Generator: "boundary", Module: "github.com/fluxcd/kustomize-controller", ModuleVersion: "v1.4.0", Source: Source{File: "boundaries/flux.yaml", SHA256: "s"}},
	}
}

func TestAssumptionValidate(t *testing.T) {
	a := sampleAssumption("interval")
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]func(*Assumption){
		"extracted evidence": func(a *Assumption) { a.Evidence = Extracted },
		"no statement":       func(a *Assumption) { a.Statement = "" },
		"no conformance":     func(a *Assumption) { a.Conformance = "" },
		"no component":       func(a *Assumption) { a.Component = "" },
	} {
		b := a
		bad(&b)
		if err := b.Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	d := Document{Schema: SchemaVersion, Assumptions: []Assumption{a, a}}
	if err := d.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate assumption") {
		t.Fatalf("duplicate assumption id: %v", err)
	}
}

// TestDiffAssumptions checks that a changed statement is a change, a new
// assumption an addition and a dropped one a removal, and that the
// document the assumption came from is not content.
func TestDiffAssumptions(t *testing.T) {
	interval, prune := sampleAssumption("interval"), sampleAssumption("prune")
	reworded := interval
	reworded.Statement = "The controller requeues after the interval."
	reworded.Evidence = Assumed
	moved := interval
	moved.Provenance.Source.SHA256 = "t"
	for _, tc := range []struct {
		name     string
		old, new []Assumption
		want     Delta
	}{
		{"reworded", []Assumption{interval}, []Assumption{reworded},
			Delta{Changed: []Change{{Kind: RecordAssumption, ID: interval.ID, Fields: []string{"statement", "evidence"}}}}},
		{"added and removed", []Assumption{interval}, []Assumption{prune},
			Delta{Added: []Change{{Kind: RecordAssumption, ID: prune.ID}}, Removed: []Change{{Kind: RecordAssumption, ID: interval.ID}}}},
		{"document edited elsewhere", []Assumption{interval}, []Assumption{moved}, Delta{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Diff(Document{Assumptions: tc.old}, Document{Assumptions: tc.new})
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
