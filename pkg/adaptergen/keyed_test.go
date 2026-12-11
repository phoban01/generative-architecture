package adaptergen_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/abstraction"
	"github.com/phoban01/generative-architecture/pkg/adaptergen"
	"github.com/phoban01/generative-architecture/pkg/ir"
)

// keyedSpec abstracts one object with the three keyed fields of ADR-0017:
// a finalizer, a condition and the owner reference name.
func keyedSpec() abstraction.Spec {
	gvk := ir.GVK{Group: "demo.architecture.local", Version: "v1alpha1", Kind: "Database"}
	return abstraction.Spec{Resources: []abstraction.Resource{{
		GVK:     gvk,
		Objects: []abstraction.Object{{ID: "db1", Namespace: "demo", Name: "db-1"}},
		Fields: []abstraction.Field{
			{Path: []string{"metadata", "finalizers", "demo.io/cleanup"}, Name: "cleanup", Type: abstraction.TypeBool},
			{Path: []string{"status", "conditions", "Ready"}, Name: "ready", Type: abstraction.TypeBool},
			{Path: []string{"metadata", "ownerReferences", "name"}, Type: abstraction.TypeString},
		},
		ValueDomains: map[string][]string{"cleanup": {"false", "true"}, "ready": {"false", "true"}},
		Identity:     [][]string{{"metadata", "name"}},
		References:   []abstraction.Reference{{Owner: true, TargetGVK: ir.GVK{Group: "cluster.x-k8s.io", Version: "v1beta2", Kind: "Cluster"}}},
	}, {
		GVK:      ir.GVK{Group: "cluster.x-k8s.io", Version: "v1beta2", Kind: "Cluster"},
		Objects:  []abstraction.Object{{ID: "cluster", Namespace: "demo", Name: "prod"}},
		Identity: [][]string{{"metadata", "name"}},
	}}}
}

// A keyed field projects through the list it lives in, and the environment
// cycles it through the same helpers (ADR-0017).
func TestKeyedFieldsProjectAndChange(t *testing.T) {
	spec := keyedSpec()
	if err := (abstraction.Abstraction{Spec: spec}).Validate(); err != nil {
		t.Fatal(err)
	}
	ps, err := adaptergen.FromSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	src, err := adaptergen.GenerateReaderProjection("generated", ps)
	if err != nil {
		t.Fatal(err)
	}
	typecheck(t, src)
	for _, want := range []string{
		`state["Database_db1_cleanup"] = keyedfield.Finalizer(obj.Object, "demo.io/cleanup")`,
		`state["Database_db1_ready"] = keyedfield.Condition(obj.Object, "Ready")`,
		`state["Database_db1_metadata_ownerReferences_name"] = keyedfield.OwnerName(obj.Object, "Cluster")`,
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("projection lacks %q", want)
		}
	}
	env, err := adaptergen.GenerateReaderEnvironment("generated", spec, []string{"db1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	typecheck(t, env)
	for _, want := range []string{
		`keyedfield.SetFinalizer(obj.Object, "demo.io/cleanup", environmentNext(keyedfield.Finalizer(obj.Object, "demo.io/cleanup"), []any{false, true}).(bool))`,
		`keyedfield.SetCondition(obj.Object, "Ready", environmentNext(keyedfield.Condition(obj.Object, "Ready"), []any{false, true}).(bool))`,
	} {
		if !strings.Contains(string(env), want) {
			t.Errorf("environment lacks %q", want)
		}
	}
	// A keyed field is a plain bool or string; a predicate or another type
	// is refused.
	bad := keyedSpec()
	bad.Resources[0].Fields[1].Type = abstraction.TypeString
	ps, err = adaptergen.FromSpec(bad)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adaptergen.GenerateReaderProjection("generated", ps); err == nil || !strings.Contains(err.Error(), "condition field is a plain bool") {
		t.Fatalf("a string condition must be refused, got %v", err)
	}
}

// A fixture sets keyed fields through the helpers and may start from a base
// manifest that carries what the abstraction does not select (ADR-0017).
func TestGenerateReplayMainKeyedFixtures(t *testing.T) {
	r := configMirrorReplay()
	r.Objects[1].Manifest = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: copy\n  namespace: demo\n  labels:\n    tier: web\n"
	r.Objects[1].Fields = append(r.Objects[1].Fields,
		adaptergen.ReplayValue{Path: []string{"metadata", "finalizers", "demo.io/cleanup"}, Type: "bool", Literal: "true", Keyed: adaptergen.KeyedField{Keyed: abstraction.KeyedFinalizer, Key: "demo.io/cleanup"}},
		adaptergen.ReplayValue{Path: []string{"status", "conditions", "Ready"}, Type: "bool", Literal: "false", Keyed: adaptergen.KeyedField{Keyed: abstraction.KeyedCondition, Key: "Ready"}},
		adaptergen.ReplayValue{Path: []string{"metadata", "ownerReferences", "name"}, Type: "string", Literal: `"prod"`, Keyed: adaptergen.KeyedField{Keyed: abstraction.KeyedOwnerName, OwnerAPIVersion: "cluster.x-k8s.io/v1beta2", OwnerKind: "Cluster"}},
	)
	src, err := adaptergen.GenerateReplayMain("main", r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`yaml.Unmarshal([]byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: copy\n  namespace: demo\n  labels:\n    tier: web\n"), &obj.Object)`,
		`keyedfield.SetFinalizer(obj.Object, "demo.io/cleanup", true)`,
		`keyedfield.SetCondition(obj.Object, "Ready", false)`,
		`keyedfield.SetOwnerName(obj.Object, "cluster.x-k8s.io/v1beta2", "Cluster", "prod")`,
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("generated program lacks %q", want)
		}
	}
	files := map[string][]byte{"main_generated.go": src}
	for _, name := range []string{"projection", "environment", "gating", "runtime"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "examples", "configmirror", "generated", name+"_generated.go"))
		if err != nil {
			t.Fatal(err)
		}
		files[name+"_generated.go"] = bytes.Replace(b, []byte("package generated"), []byte("package main"), 1)
	}
	typecheckPackage(t, files)
}
