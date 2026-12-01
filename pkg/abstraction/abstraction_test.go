package abstraction

import (
	"reflect"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/ir"
)

func TestLoadAndDerive(t *testing.T) {
	a, err := Load("testdata/database.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "database" || len(a.Spec.Resources) != 2 || a.Spec.Bounds.MaxInvocations != 4 || len(a.Spec.Excludes) != 2 {
		t.Fatalf("unexpected document %+v", a)
	}
	vars := a.StateVariables()
	want := map[string][2]string{
		"Database_db1_exists":                      {"bool", "false"},
		"Database_db1_status_endpoint":             {"string", `""`},
		"DatabaseInstance_inst1_exists":            {"bool", "false"},
		"DatabaseInstance_inst1_spec_databaseName": {"string", `""`},
		"DatabaseInstance_inst1_status_endpoint":   {"string", `""`},
		"invocations":                              {"int", "0"},
		"compatible":                               {"bool", "false"},
	}
	if len(vars) != len(want) {
		t.Fatalf("expected %d variables, got %v", len(want), a.SortedVariables())
	}
	for name, w := range want {
		v, ok := vars[name]
		if !ok || v.Type != w[0] || string(v.Initial) != w[1] {
			t.Fatalf("%s: got %+v, want %v", name, v, w)
		}
	}
	sorted := a.SortedVariables()
	if sorted[0] != "DatabaseInstance_inst1_exists" || sorted[len(sorted)-1] != "invocations" {
		t.Fatalf("unexpected order %v", sorted)
	}
}

func valid() Abstraction {
	db := ir.GVK{Group: "g", Version: "v1", Kind: "Database"}
	return Abstraction{Name: "x", Spec: Spec{
		Resources: []Resource{{
			GVK:          db,
			Objects:      []Object{{ID: "db1", Namespace: "ns", Name: "db-1"}},
			Fields:       []Field{{Path: []string{"status", "endpoint"}, Type: TypeString}},
			ValueDomains: map[string][]string{"status.endpoint": {`""`, `"a"`}},
		}},
		Locals: []Local{{Name: "n", Type: TypeInt}},
		Bounds: Bounds{MaxObjectsPerResource: 1},
	}}
}

func TestValidateFailures(t *testing.T) {
	if err := valid().Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		mutate func(*Abstraction)
		want   string
	}{
		"unknown field type":          {func(a *Abstraction) { a.Spec.Resources[0].Fields[0].Type = "float" }, "unknown type"},
		"empty domain":                {func(a *Abstraction) { a.Spec.Resources[0].ValueDomains["status.endpoint"] = nil }, "empty"},
		"domain for undeclared field": {func(a *Abstraction) { a.Spec.Resources[0].ValueDomains["spec.size"] = []string{`"s"`} }, "undeclared field"},
		"no objects":                  {func(a *Abstraction) { a.Spec.Resources[0].Objects = nil }, "at least one object"},
		"owner reference with a path": {func(a *Abstraction) {
			a.Spec.Resources[0].References = append(a.Spec.Resources[0].References, Reference{Owner: true, Path: []string{"metadata", "name"}, TargetGVK: a.Spec.Resources[0].GVK})
		}, "an owner reference takes no path"},
		"owner reference to an undeclared kind": {func(a *Abstraction) {
			a.Spec.Resources[0].References = append(a.Spec.Resources[0].References, Reference{Owner: true, TargetGVK: ir.GVK{Group: "x", Version: "v1", Kind: "Nope"}})
		}, "reference owner targets undeclared resource"},
		"too many objects": {func(a *Abstraction) {
			a.Spec.Resources[0].Objects = append(a.Spec.Resources[0].Objects, Object{ID: "db2", Name: "db-2"})
		}, "exceed"},
		"bad object id": {func(a *Abstraction) { a.Spec.Resources[0].Objects[0].ID = "db-1" }, "identifier"},
		"unknown reference target": {func(a *Abstraction) {
			a.Spec.Resources[0].References = []Reference{{Path: []string{"spec", "tenant"}, TargetGVK: ir.GVK{Group: "g", Version: "v1", Kind: "Tenant"}}}
		}, "undeclared resource"},
		"unknown local type": {func(a *Abstraction) { a.Spec.Locals[0].Type = "list" }, "unknown type"},
		"local collides":     {func(a *Abstraction) { a.Spec.Locals[0].Name = "Database_db1_exists" }, "collides"},
		"negative bound":     {func(a *Abstraction) { a.Spec.Bounds.MaxInvocations = -1 }, "negative"},
	}
	for name, c := range cases {
		a := valid()
		c.mutate(&a)
		err := a.Validate()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: got %v, want error containing %q", name, err, c.want)
		}
	}
}

// A named predicate field addresses an annotation key, which is not an
// identifier, and derives one bool variable named by the field.
func TestAnnotationPredicateField(t *testing.T) {
	contract := Field{Path: []string{"metadata", "annotations", "architecture.local/provisioning-contract"}, Name: "contractSatisfied", Type: TypeBool, Equals: `"v1"`}
	a := valid()
	a.Spec.Resources[0].Fields = append(a.Spec.Resources[0].Fields, contract)
	a.Spec.Resources[0].ValueDomains["contractSatisfied"] = []string{"false", "true"}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	v, ok := a.StateVariables()["Database_db1_contractSatisfied"]
	if !ok || v.Type != TypeBool || v.Initial != "false" {
		t.Fatalf("derived %v", a.SortedVariables())
	}
	if got, ok := contract.Compared(); !ok || got != "v1" {
		t.Fatalf("Compared() = %q, %v", got, ok)
	}
	if contract.Key() != "contractSatisfied" || (Field{Path: []string{"status", "endpoint"}}).Key() != "status.endpoint" {
		t.Fatal("unexpected field keys")
	}
	cases := map[string]struct {
		mutate func(*Field)
		want   string
	}{
		"map key without name":    {func(f *Field) { f.Name = "" }, "needs a name"},
		"map key outside map":     {func(f *Field) { f.Path = []string{"spec", "a.b/c", "x"} }, "must be an identifier"},
		"map key nested deeper":   {func(f *Field) { f.Path = []string{"metadata", "annotations", "a/b", "c"} }, "must be an identifier"},
		"empty map key":           {func(f *Field) { f.Path = []string{"metadata", "labels", ""} }, "must be an identifier"},
		"name not an identifier":  {func(f *Field) { f.Name = "contract_satisfied" }, "identifier"},
		"predicate not bool":      {func(f *Field) { f.Type = TypeString }, "has type bool"},
		"predicate not a literal": {func(f *Field) { f.Equals = "v1" }, "not a string literal"},
		"plain named label field": {func(f *Field) { f.Path, f.Name = []string{"metadata", "labels", "x/y"}, "endpoint"; f.Equals = "" }, ""},
	}
	for name, c := range cases {
		f := contract
		c.mutate(&f)
		a := valid()
		a.Spec.Resources[0].Fields = append(a.Spec.Resources[0].Fields, f)
		err := a.Validate()
		if c.want == "" {
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: got %v, want error containing %q", name, err, c.want)
		}
	}
	// Two fields with the same key are rejected, whether named or not.
	a = valid()
	a.Spec.Resources[0].Fields = append(a.Spec.Resources[0].Fields, Field{Path: []string{"metadata", "labels", "x/y"}, Name: "dup", Type: TypeString}, Field{Path: []string{"spec", "other"}, Name: "dup", Type: TypeString})
	if err := a.Validate(); err == nil || !strings.Contains(err.Error(), "declared twice") {
		t.Fatalf("duplicate field name: %v", err)
	}
}

func TestLoadRejectsWrongKind(t *testing.T) {
	if _, err := Load("../../examples/database/constraints.yaml"); err == nil {
		t.Fatal("ModelConstraints accepted as Abstraction")
	}
}

func TestPopulations(t *testing.T) {
	s := Spec{Resources: []Resource{
		{GVK: ir.GVK{Version: "v1", Kind: "ConfigMap"}, Objects: []Object{{ID: "source"}, {ID: "copy"}}},
		{GVK: ir.GVK{Group: "demo", Version: "v1", Kind: "Database"}, Objects: []Object{{ID: "db1"}}},
	}}
	got := s.Populations()
	want := map[string][]string{"ConfigMap_objects": {"source", "copy"}, "Database_objects": {"db1"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Populations() = %v, want %v", got, want)
	}
}

func TestOwnerReferenceValidates(t *testing.T) {
	a := valid()
	a.Spec.Resources[0].References = append(a.Spec.Resources[0].References, Reference{Owner: true, TargetGVK: a.Spec.Resources[0].GVK})
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
}

// A local of list type is accepted and starts empty; an unknown type is not.
func TestListLocal(t *testing.T) {
	a := valid()
	a.Spec.Locals = append(a.Spec.Locals, Local{Name: "active", Type: TypeList})
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	if v := a.StateVariables()["active"]; v.Type != "list(string)" || v.Initial != "[]" {
		t.Fatalf("list local %+v", v)
	}
	a.Spec.Resources[0].Fields[0].Type = "set"
	if err := a.Validate(); err == nil || !strings.Contains(err.Error(), "unknown type") {
		t.Fatalf("unknown field type accepted: %v", err)
	}
}

// A local's values are literals of its type; a bool chooses between true
// and false without declaring them.
func TestLocalValues(t *testing.T) {
	a := valid()
	a.Spec.Locals = append(a.Spec.Locals, Local{Name: "phase", Type: TypeString, Values: []string{`"due"`, `"late"`}}, Local{Name: "late", Type: TypeBool})
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	if v, ok := a.ChoiceValues("phase"); !ok || len(v) != 2 || v[1] != `"late"` {
		t.Fatalf("phase values %v %v", v, ok)
	}
	if v, ok := a.ChoiceValues("late"); !ok || len(v) != 2 || v[0] != "false" {
		t.Fatalf("late values %v %v", v, ok)
	}
	if _, ok := a.ChoiceValues("n"); ok {
		t.Fatal("an int local without values has choice values")
	}
	a.Spec.Locals[1].Values = []string{"due"}
	if err := a.Validate(); err == nil || !strings.Contains(err.Error(), "not a string literal") {
		t.Fatalf("bare word accepted as a string value: %v", err)
	}
}

// A field of list type is accepted without a value domain and starts empty.
func TestListField(t *testing.T) {
	a := valid()
	a.Spec.Resources[0].Fields = append(a.Spec.Resources[0].Fields, Field{Path: []string{"status", "active"}, Type: TypeList})
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	if v := a.StateVariables()["Database_db1_status_active"]; v.Type != TypeList || v.Initial != "[]" {
		t.Fatalf("list field variable %+v", v)
	}
	a.Spec.Resources[0].ValueDomains["status.active"] = []string{"[]"}
	if err := a.Validate(); err == nil || !strings.Contains(err.Error(), "takes no value domain") {
		t.Fatalf("value domain on a list field accepted: %v", err)
	}
}

// A finalizer is selected as a keyed bool field under metadata.finalizers:
// its membership on the object (ADR-0014).
func TestFinalizerIsAKeyedField(t *testing.T) {
	f := Field{Path: []string{"metadata", "finalizers", "infrastructure.cluster.x-k8s.io/cluster"}, Name: "clusterFinalizer", Type: TypeBool}
	key, err := validField(f)
	if err != nil || key != "clusterFinalizer" {
		t.Fatalf("key %q, err %v", key, err)
	}
	if _, err := validField(Field{Path: f.Path, Type: TypeBool}); err == nil {
		t.Fatal("a keyed finalizer field needs a name")
	}
}

// A condition is selected as a keyed bool field under status.conditions
// (ADR-0015).
func TestConditionIsAKeyedField(t *testing.T) {
	key, err := validField(Field{Path: []string{"status", "conditions", "Ready"}, Name: "ready", Type: TypeBool})
	if err != nil || key != "ready" {
		t.Fatalf("key %q, err %v", key, err)
	}
}
