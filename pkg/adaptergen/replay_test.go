package adaptergen_test

import (
	"bytes"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phoban01/generative-architecture/pkg/adaptergen"
	"github.com/phoban01/generative-architecture/pkg/adaptergen/internal/fixture"
	"github.com/phoban01/generative-architecture/pkg/ir"
	"golang.org/x/tools/go/packages"
)

// typecheckPackage typechecks several generated files as one package of
// this module, in an overlay.
func typecheckPackage(t *testing.T, files map[string][]byte) {
	t.Helper()
	typecheckWith(t, files, nil)
}

// typecheckWith also overlays extra files into the repository, keyed by
// their path relative to the module root, such as a generated file of
// another package.
func typecheckWith(t *testing.T, files, extra map[string][]byte) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	const virtual = "pkg/adaptergen/internal/replaycheck"
	overlay := map[string][]byte{}
	for name, src := range files {
		overlay[filepath.Join(root, filepath.FromSlash(virtual), name)] = src
	}
	for name, src := range extra {
		overlay[filepath.Join(root, name)] = src
	}
	cfg := &packages.Config{
		Dir:     root,
		Mode:    packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps,
		Overlay: overlay,
	}
	pkgs, err := packages.Load(cfg, "./"+virtual)
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 1 {
		t.Fatalf("expected one package, got %d", len(pkgs))
	}
	for _, e := range pkgs[0].Errors {
		t.Errorf("generated source: %v", e)
	}
	if t.Failed() {
		t.Fatalf("generated program does not typecheck:\n%s", files["main_generated.go"])
	}
}

// configMirrorReplay describes ConfigMirror's replay: two ConfigMaps, the
// source read through the cache, and a reconciler with a cached client, a
// direct reader and the target key.
func configMirrorReplay() adaptergen.ReplayMain {
	configMap := ir.GVK{Version: "v1", Kind: "ConfigMap"}
	r := adaptergen.ReplayMain{
		Types: []adaptergen.ReplayType{{Import: "k8s.io/api/core/v1", Name: "ConfigMap", Resource: configMap}},
		Objects: []adaptergen.ReplayObject{
			{Resource: configMap, Namespace: "demo", Name: "source", Fields: []adaptergen.ReplayValue{{Path: []string{"data", "value"}, Type: "string", Literal: `"a"`}}, Cached: true},
			{Resource: configMap, Namespace: "demo", Name: "copy", Fields: []adaptergen.ReplayValue{{Path: []string{"data", "value"}, Type: "string", Literal: `""`}}},
		},
		Key:        ir.ObjectRef{Namespace: "demo", Name: "source"},
		RetryTicks: 2,
	}
	r.Reconciler.Import = "github.com/phoban01/generative-architecture/examples/configmirror"
	r.Reconciler.Name = "Reconciler"
	r.Reconciler.Fields = []adaptergen.ReplayField{
		{Name: "Client", Kind: adaptergen.ReplayClient},
		{Name: "APIReader", Kind: adaptergen.ReplayReader},
		{Name: "Target", Kind: adaptergen.ReplayKey, Key: ir.ObjectRef{Namespace: "demo", Name: "copy"}},
	}
	return r
}

// The replay program typechecks beside ConfigMirror's generated
// projection, environment, gating and runtime files, renamed to package
// main, and wires the reconciler as the hand-written adapter does.
func TestGenerateReplayMain(t *testing.T) {
	src, err := adaptergen.GenerateReplayMain("main", configMirrorReplay())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`observer.Client(cr.SplitClient(api, cache), "cached")`,
		`observer.Reader(api, "direct")`,
		`client.ObjectKey{Namespace: "demo", Name: "copy"}`,
		`scheme.AddKnownTypes(gv, &p1.ConfigMap{}, &p1.ConfigMapList{})`,
		`unstructured.SetNestedField(obj.Object, "a", "data", "value")`,
		`cache = append(cache, obj.DeepCopy())`,
		`WithRESTMapper(newMapper())`,
		`mapper.Add(schema.GroupVersionKind{Group: "", Version: "v1", Kind: "ConfigMap"}, meta.RESTScopeNamespace)`,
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

// Without a cached object the program builds one API client and wires the
// manager's client to it directly.
func TestGenerateReplayMainWithoutCache(t *testing.T) {
	r := configMirrorReplay()
	r.Objects[0].Cached = false
	src, err := adaptergen.GenerateReplayMain("main", r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "cache client.Client") || !strings.Contains(string(src), `observer.Client(api, "direct")`) {
		t.Fatalf("program without a cache:\n%s", src)
	}
}

func TestGenerateReplayMainRejects(t *testing.T) {
	for name, edit := range map[string]func(*adaptergen.ReplayMain){
		"unknown field kind":  func(r *adaptergen.ReplayMain) { r.Reconciler.Fields[0].Kind = "manager" },
		"unregistered object": func(r *adaptergen.ReplayMain) { r.Objects[0].Resource.Kind = "Secret" },
		"key without object":  func(r *adaptergen.ReplayMain) { r.Reconciler.Fields[2].Key = ir.ObjectRef{} },
		"missing key":         func(r *adaptergen.ReplayMain) { r.Key = ir.ObjectRef{} },
	} {
		t.Run(name, func(t *testing.T) {
			r := configMirrorReplay()
			edit(&r)
			if _, err := adaptergen.GenerateReplayMain("main", r); err == nil {
				t.Fatal("generated a program from an invalid description")
			}
		})
	}
}

// A contained replay follows the schedule the description names and
// observes the controller through the gate and the worker's result.
func TestGenerateReplayMainContained(t *testing.T) {
	r := configMirrorReplay()
	r.Contained, r.Begin, r.Finish = true, "begin", []string{"finish", "finishError"}
	src, err := adaptergen.GenerateReplayMain("main", r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`conformance.ReplayContained(ctx, m, trace, a, a.observed, replaySchedule())`,
		`conformance.Schedule{Begin: "begin", Finish: []string{"finish", "finishError"}, Effects: map[string]conformance.EffectEvent{}, Unobserved: map[string]bool{}}`,
		`case b := <-a.gate.Boundaries():`,
		`event, ok := RuntimeFinish(end.outcome)`,
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("generated program lacks %q", want)
		}
	}
	if strings.Contains(string(src), "fixedClock") {
		t.Error("a program without a clock field declares the clock type")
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
	r.Begin = ""
	if _, err := adaptergen.GenerateReplayMain("main", r); err == nil {
		t.Fatal("a contained replay without a begin event was generated")
	}
}

// A clock field reads the declared instant.
func TestGenerateReplayMainClock(t *testing.T) {
	r := configMirrorReplay()
	r.Reconciler.Fields = append(r.Reconciler.Fields, adaptergen.ReplayField{Name: "Clock", Kind: adaptergen.ReplayClock})
	if _, err := adaptergen.GenerateReplayMain("main", r); err == nil || !strings.Contains(err.Error(), "needs the instant") {
		t.Fatalf("a clock field without an instant: %v", err)
	}
	r.Clock = time.Date(2026, 1, 1, 0, 0, 30, 500, time.UTC)
	src, err := adaptergen.GenerateReplayMain("main", r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`fixedClock{t: time.Unix(1767225630, 500).UTC()},`,
		`func (c fixedClock) Now() time.Time { return c.t }`,
		`r.Clock = "2026-01-01T00:00:30.0000005Z"`,
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("generated program lacks %q", want)
		}
	}
}

// A List with a field selector on the request's name needs an index on the
// fake client: objects are indexed under their controller owner's name.
func TestGenerateReplayMainIndex(t *testing.T) {
	r := configMirrorReplay()
	r.Indexes = []adaptergen.ReplayIndex{{Resource: r.Types[0].Resource, Field: ".metadata.controller", OwnerKind: "ConfigMap"}}
	src, err := adaptergen.GenerateReplayMain("main", r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `.WithIndex(&p1.ConfigMap{}, ".metadata.controller", indexOwner("ConfigMap"))`) {
		t.Fatalf("generated program lacks the index:\n%s", src)
	}
	r.Indexes[0].Resource.Kind = "Secret"
	if _, err := adaptergen.GenerateReplayMain("main", r); err == nil {
		t.Fatal("an index on an unregistered type was generated")
	}
}

// A gate fills the reconciler's service fields with proxies over stubs
// through the inject function of the reconciler's package; a passthrough
// kind is registered and served from its manifests; a recorder field gets
// a recorder that drops events; unobserved effects reach the schedule.
func TestGenerateReplayMainGates(t *testing.T) {
	reconciler, err := fixture.ReconcilerType()
	if err != nil {
		t.Fatal(err)
	}
	// The interface comes from the same load as the reconciler, so the
	// field types are identical to it.
	iface := reconciler.Obj().Pkg().Scope().Lookup("Provisioner").Type().(*types.Named)
	st := reconciler.Underlying().(*types.Struct)
	var direct, factory types.Type
	for i := 0; i < st.NumFields(); i++ {
		switch st.Field(i).Name() {
		case "Provisioner":
			direct = st.Field(i).Type()
		case "provision":
			factory = st.Field(i).Type()
		}
	}
	r := configMirrorReplay()
	r.Reconciler.Import, r.Reconciler.Name = fixture.ProvisionerPath, "Reconciler"
	r.Reconciler.Fields = []adaptergen.ReplayField{{Name: "Client", Kind: adaptergen.ReplayClient}, {Name: "Recorder", Kind: adaptergen.ReplayRecorder}}
	r.Gates = []adaptergen.ReplayGate{{Iface: iface, Fields: []adaptergen.ReplayGateField{{Name: "Provisioner", Type: direct}, {Name: "provision", Type: factory}}}}
	r.Unobserved = []string{"tag"}
	r.Contained, r.Begin, r.Finish = true, "begin", []string{"finish", "finishError"}
	r.Passthrough = []adaptergen.ReplayPassthrough{{Import: r.Types[0].Import, Name: "Secret", Resource: ir.GVK{Version: "v1", Kind: "Secret"}, Objects: []string{"apiVersion: v1\nkind: Secret\nmetadata:\n  name: credentials\n  namespace: default\n"}}}
	src, err := adaptergen.GenerateReplayMain("main", r)
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	for _, want := range []string{
		`.ArchReplayInject(r, ProvisionerProxy{Provisioner: ProvisionerStub{}, Gate: a.gate, Context: ctx}, func(string) `,
		".Provisioner {\n\t\treturn ProvisionerProxy{Provisioner: ProvisionerStub{}, Gate: a.gate, Context: ctx}\n\t})",
		`Recorder: &record.FakeRecorder{},`,
		`passthroughClient{Client: observer.Client(cr.SplitClient(api, cache), "cached"), direct: api}`,
		`Unobserved: map[string]bool{"tag": true}`,
		`r.Unobserved = []string{"tag"}`,
		`schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Secret"}: true,`,
		`yaml.Unmarshal([]byte("apiVersion: v1\nkind: Secret\nmetadata:\n  name: credentials\n  namespace: default\n"), &obj.Object)`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("generated program lacks %q", want)
		}
	}
	proxy, err := adaptergen.GenerateInterfaceProxy("main", iface, fixture.ProvisionerEffects())
	if err != nil {
		t.Fatal(err)
	}
	stub, err := adaptergen.GenerateInterfaceStub("main", iface)
	if err != nil {
		t.Fatal(err)
	}
	inject, err := adaptergen.GenerateReplayInject("fixture", fixture.ProvisionerPath, "Reconciler", r.Gates)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(inject), "func ArchReplayInject(r *Reconciler, v0 Provisioner, v1 func(name string) Provisioner) {\n\tr.Provisioner = v0\n\tr.provision = v1\n}") {
		t.Fatalf("inject function:\n%s", inject)
	}
	files := map[string][]byte{"main_generated.go": src, "proxy_generated.go": proxy, "stub_generated.go": stub}
	for _, name := range []string{"projection", "environment", "gating", "runtime"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "examples", "configmirror", "generated", name+"_generated.go"))
		if err != nil {
			t.Fatal(err)
		}
		files[name+"_generated.go"] = bytes.Replace(b, []byte("package generated"), []byte("package main"), 1)
	}
	typecheckWith(t, files, map[string][]byte{filepath.Join("pkg", "adaptergen", "internal", "fixture", "archreplay_inject_generated.go"): inject})
	for _, bad := range []func(*adaptergen.ReplayMain){
		func(r *adaptergen.ReplayMain) { r.Gates[0].Fields[0].Type = types.Typ[types.String] },
		func(r *adaptergen.ReplayMain) { r.Gates = append(r.Gates, r.Gates[0]) },
		func(r *adaptergen.ReplayMain) { r.Passthrough[0].Resource = r.Types[0].Resource },
	} {
		r := configMirrorReplay()
		r.Gates = []adaptergen.ReplayGate{{Iface: iface, Fields: []adaptergen.ReplayGateField{{Name: "Provisioner", Type: direct}}}}
		r.Passthrough = []adaptergen.ReplayPassthrough{{Import: r.Types[0].Import, Name: "Secret", Resource: ir.GVK{Version: "v1", Kind: "Secret"}}}
		bad(&r)
		if _, err := adaptergen.GenerateReplayMain("main", r); err == nil {
			t.Error("an invalid gate or passthrough was generated")
		}
	}
}

// A replay with helper shapes is contained: the program groups the inner
// calls of one invocation and classifies them together (ADR-0017).
func TestGenerateReplayMainShapes(t *testing.T) {
	r := configMirrorReplay()
	r.Shapes = []adaptergen.ReplayShape{{Effect: "readSource", Shape: "ownerRead"}}
	if _, err := adaptergen.GenerateReplayMain("main", r); err == nil || !strings.Contains(err.Error(), "must be contained") {
		t.Fatalf("shapes without a contained replay must be refused, got %v", err)
	}
	r.Contained, r.Begin, r.Finish = true, "begin", []string{"finish", "finishError"}
	src, err := adaptergen.GenerateReplayMain("main", r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"readSource": "ownerRead",`,
		`inv := cr.NewShapeInvocation(shape, admitted, p.b.Call)`,
		`Silent: o.Silent}`,
		`func (p *pendingBoundary) CompleteCandidates(ctx context.Context, admitted []string, inject bool) (map[string]string, error)`,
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
