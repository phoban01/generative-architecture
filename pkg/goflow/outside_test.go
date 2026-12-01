package goflow

import (
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/expr"
)

func scheduleOptions() Options {
	opts := Options{
		Scope: map[string]expr.Symbol{
			"scheduleBroken": {Type: "bool", Quint: "scheduleBroken"},
			"noRun":          {Type: "bool", Quint: "noRun"},
			"hasLast":        {Type: "bool", Quint: "hasLast"},
			"deadline":       {Type: "int", Quint: "deadline"},
		},
		Bindings: map[string]expr.Expression{"due.IsZero()": "noRun", "last != nil": "hasLast"},
		Outside: map[string]OutsideStatement{
			"due, err := r.nextRun(db)": {Results: map[string]expr.Expression{"err": "scheduleBroken"}},
			"var last *time.Time":       {},
			"last = due":                {},
		},
		Returns: []Return{{Type: "bool"}, {Error: true}},
	}
	opts.Field = func(root string, path []string) (expr.Expression, bool) {
		if root == "db" && strings.Join(path, ".") == "spec.deadline" {
			return "deadline", true
		}
		return "", false
	}
	return opts
}

// An outside statement adds no node; its error result lowers to the bound
// boolean, its opaque results are covered by choices, and nil written to
// a selected field is the zero value (ADR-0013).
func TestOutsideStatementsBindResults(t *testing.T) {
	l := loadFixture(t, "./pkg/goflow/testdata/typed", "Reconciler", "Schedule")
	p, err := ExtractTyped(l, scheduleOptions())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"scheduleBroken": false, "noRun": false, "hasLast": false}
	var zeroed bool
	for _, n := range p.Nodes {
		if n.Kind == "branch" {
			if _, ok := want[string(n.Expression)]; ok {
				want[string(n.Expression)] = true
			}
		}
		if n.Kind == "assign" && n.Updates["deadline"] == "0" {
			zeroed = true
		}
	}
	for e, seen := range want {
		if !seen {
			t.Errorf("no branch on %s", e)
		}
	}
	if !zeroed {
		t.Errorf("nil did not write the zero value")
	}
	if len(p.Nodes) != 7 {
		t.Errorf("got %d nodes, want 3 branches and 4 returns and assignments:\n%+v", len(p.Nodes), p.Nodes)
	}
}

// An opaque result used outside a choice is a diagnostic that names the
// statement's result, and a result the statement does not define is one too.
func TestOutsideResultsAreChecked(t *testing.T) {
	l := loadFixture(t, "./pkg/goflow/testdata/typed", "Reconciler", "Schedule")
	opts := scheduleOptions()
	opts.Outside["due, err := r.nextRun(db)"] = OutsideStatement{}
	_, err := ExtractTyped(l, opts)
	if d, ok := AsDiagnostic(err); !ok || !strings.Contains(d.Reason, "err is a result of an outside statement") {
		t.Fatalf("got %v, want the opaque result diagnostic", err)
	}
	opts = scheduleOptions()
	opts.Outside["due, err := r.nextRun(db)"] = OutsideStatement{Results: map[string]expr.Expression{"other": "noRun"}}
	_, err = ExtractTyped(l, opts)
	if d, ok := AsDiagnostic(err); !ok || !strings.Contains(d.Reason, "defines no result local other") {
		t.Fatalf("got %v, want the undefined result diagnostic", err)
	}
}

// A dereference of an outside result lowers to its bound expression.
func TestOutsideResultDereference(t *testing.T) {
	l := loadFixture(t, "./pkg/goflow/testdata/typed", "Reconciler", "Count")
	opts := Options{
		Outside: map[string]OutsideStatement{"c, _ := r.counter(db)": {Results: map[string]expr.Expression{"c": "3"}}},
		Returns: []Return{{Type: "int"}},
	}
	p, err := ExtractTyped(l, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Nodes) != 1 || p.Nodes[p.Entry].Expression != "3" {
		t.Fatalf("nodes %+v", p.Nodes)
	}
}
