package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/goflow"
	"github.com/phoban01/generative-architecture/pkg/ir"
	"github.com/phoban01/generative-architecture/pkg/project"
	"github.com/phoban01/generative-architecture/pkg/report"
)

const externalProject = "testdata/external/project.yaml"

// TestReplayExternalGate replays the external-effect fixture through the
// generated adapter: the Cloud interface the reconciler holds is a gate
// whose released calls reach a stub, the inject function sets the field
// from the reconciler's package through the build overlay, and the Secret
// the project declares as a passthrough is served from its manifest
// (ADR-0016). The saved traces cover both declared outcomes of the call.
func TestReplayExternalGate(t *testing.T) {
	out, err := generateTo(t, externalProject)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"gate_cloud_generated.go", "stub_cloud_generated.go", filepath.Join(adapterOverlayDir, "cmd", "arch", "testdata", "external", injectFile)} {
		if _, err := os.Stat(filepath.Join(out, adapterDir, name)); err != nil {
			t.Fatalf("arch generate wrote no %s: %v", name, err)
		}
	}
	main, err := os.ReadFile(filepath.Join(out, adapterDir, "main_generated.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ArchReplayInject(r, CloudProxy{Cloud: CloudStub{}, Gate: a.gate, Context: ctx})",
		`scheme.AddKnownTypes(gv, &p1.Secret{}, &p1.SecretList{})`,
		"name: cloud-credentials",
	} {
		if !strings.Contains(string(main), want) {
			t.Errorf("the adapter lacks %q", want)
		}
	}
	traces := filepath.Join(filepath.Dir(externalProject), "traces", "*.itf.json")
	if _, err := arch(t, externalProject, out, true, "replay", "--traces", traces); err != nil {
		t.Fatalf("verification mode must pass through the gate: %v", err)
	}
	v := readVerification(t, filepath.Join(out, replayReport))
	if v.Result != report.Passed || v.Traces != 3 || len(v.Findings) != 0 || v.Replay == nil || v.Replay.Pinned != 3 || len(v.Replay.Unobserved) != 0 {
		t.Fatalf("report %s: %d traces, findings %+v, replay %+v", v.Result, v.Traces, v.Findings, v.Replay)
	}
	if len(v.Generated) != 9 {
		t.Fatalf("the report lists %d generated files, want the IR and 8 adapter files: %v", len(v.Generated), v.Generated)
	}
}

// TestGateFieldsCAPA finds the gates of the AWSCluster reconciler: the four
// service factories return the interfaces the declared effects are methods
// of, and the five effects on concrete service types reach no field.
func TestGateFieldsCAPA(t *testing.T) {
	p := loadCAPA(t)
	l, err := goflow.LoadWith(p.Root, goflow.Selector{Package: "sigs.k8s.io/cluster-api-provider-aws/v2/controllers", Receiver: "AWSClusterReconciler", Method: reconcileMethod}, goflow.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	external, err := loadExternals(mustLoadProject(t, filepath.Join(capaDir, "cluster.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	var effects []ir.Effect
	for _, e := range goflow.ExternalByID(external) {
		effects = append(effects, e)
	}
	sort.Slice(effects, func(i, j int) bool { return effects[i].ID < effects[j].ID })
	gates, unobserved := gateFields(l, "AWSClusterReconciler", effects)
	var got []string
	for _, g := range gates {
		got = append(got, g.name+":"+g.iface.Obj().Name())
	}
	want := []string{"ec2ServiceFactory:EC2Interface", "networkServiceFactory:NetworkInterface", "elbServiceFactory:ELBInterface", "securityGroupFactory:SecurityGroupInterface"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("gates %v, want %v", got, want)
	}
	var free []string
	for id := range unobserved {
		free = append(free, id)
	}
	sort.Strings(free)
	if strings.Join(free, " ") != "deleteBucket deleteEC2Events garbageCollect reconcileBucket reconcileEC2Events" {
		t.Fatalf("unobserved %v: %v", free, unobserved)
	}
	if !strings.Contains(unobserved["garbageCollect"], "no field of AWSClusterReconciler holds") {
		t.Fatalf("reason %q", unobserved["garbageCollect"])
	}
	scalars := scalarFields(l, "AWSClusterReconciler")
	for _, name := range []string{"WatchFilterValue", "ExternalResourceGC", "AlternativeGCStrategy", "TagUnmanagedNetworkResources", "MaxWaitActiveUpdateDelete"} {
		if !scalars[name] {
			t.Errorf("%s is not a scalar field: %v", name, scalars)
		}
	}
	if scalars["Recorder"] || scalars["Client"] {
		t.Errorf("scalars include an interface field: %v", scalars)
	}
}

func mustLoadProject(t *testing.T, path string) project.Project {
	t.Helper()
	p, err := loadProject(globals{project: path})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestScratchModule pins the go.mod of the scratch module a pinned project's
// adapter builds in, and the library requirement arch built from source
// takes from ARCH_LIBRARY.
func TestScratchModule(t *testing.T) {
	mod := scratchModule("example.com/provider/v2", "v2.13.1", "require example.com/lib v0.1.0\n", false)
	if strings.Contains(mod, "replace example.com/provider/v2") {
		t.Errorf("go.mod replaces the module without a local copy:\n%s", mod)
	}
	if local := scratchModule("example.com/provider/v2", "v2.13.1", "", true); !strings.HasSuffix(local, "\nreplace example.com/provider/v2 => ./module\n") {
		t.Errorf("go.mod lacks the replace of the local copy:\n%s", local)
	}
	for _, want := range []string{"module archreplay\n", "\ngo 1.", "\nrequire example.com/provider/v2 v2.13.1\nrequire example.com/lib v0.1.0\n"} {
		if !strings.Contains(mod, want) {
			t.Errorf("go.mod lacks %q:\n%s", want, mod)
		}
	}
	t.Setenv(libraryEnv, "")
	if _, err := libraryRequirement(); err == nil || !strings.Contains(err.Error(), libraryEnv) {
		t.Fatalf("built from source without %s: %v", libraryEnv, err)
	}
	t.Setenv(libraryEnv, t.TempDir())
	if _, err := libraryRequirement(); err == nil || !strings.Contains(err.Error(), "not a module checkout") {
		t.Fatalf("a directory without go.mod: %v", err)
	}
	t.Setenv(libraryEnv, "../..")
	req, err := libraryRequirement()
	if err != nil {
		t.Fatal(err)
	}
	root, _ := filepath.Abs("../..")
	if !strings.Contains(req, "generative-architecture v0.0.0\n") || !strings.Contains(req, "=> "+root+"\n") {
		t.Fatalf("requirement %q", req)
	}
}
