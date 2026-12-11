package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/ir"
	"github.com/phoban01/generative-architecture/pkg/krm"
	"github.com/phoban01/generative-architecture/pkg/project"
	"github.com/phoban01/generative-architecture/pkg/report"
)

// capaDir holds the project documents of the pinned Cluster API Provider
// AWS module (Checkpoint D, ADR-0014). The module itself is read from the
// Go module cache; PIN.md records the pin and the commands that fill the
// cache.
const capaDir = "../../testdata/external/capa"

// capaSum is the zip hash of the pinned module version, as go.sum records
// it. The cache is verified against it by the go command, so this one
// value pins every upstream file.
const capaSum = "h1:/IgIR9/m9rYj7CSTBWMm2Kn3EIKOpwK06GheYvhMFEc="

// loadCAPA loads the pinned project. The go command stays offline for the
// rest of the test binary once a pinned project is loaded; t.Setenv
// restores the variables when the test ends.
func loadCAPA(t *testing.T) project.Project {
	t.Helper()
	for _, name := range []string{"GOPROXY", "GOWORK", "GOFLAGS"} {
		t.Setenv(name, os.Getenv(name))
	}
	p, err := loadProject(globals{project: filepath.Join(capaDir, "project.yaml")})
	if err != nil {
		t.Fatalf("%v\nif the module is missing, run the go mod download commands in %s/PIN.md", err, capaDir)
	}
	return p
}

// TestExternalCAPAPinned checks that the module cache holds the pinned
// version with the recorded zip hash, so the extractor reads the upstream
// source the pin names.
func TestExternalCAPAPinned(t *testing.T) {
	p := loadCAPA(t)
	if !p.Pinned() || p.Spec.Version != "v2.13.1" || p.ModuleSum != capaSum {
		t.Fatalf("pin %s %s, want v2.13.1 %s", p.Spec.Version, p.ModuleSum, capaSum)
	}
	if !strings.HasSuffix(filepath.ToSlash(p.Root), "sigs.k8s.io/cluster-api-provider-aws/v2@v2.13.1") || p.Root == p.Dir {
		t.Fatalf("module root %s", p.Root)
	}
	if _, err := os.Stat(filepath.Join(p.Root, "controllers", "awscluster_controller.go")); err != nil {
		t.Fatal(err)
	}
}

// TestExternalCAPAProject loads the catalog from CRDs in two pinned
// modules, the provider's own and Cluster API's.
func TestExternalCAPAProject(t *testing.T) {
	p := loadCAPA(t)
	cat, err := p.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, gvk := range []ir.GVK{
		{Group: "infrastructure.cluster.x-k8s.io", Version: "v1beta2", Kind: "AWSCluster"},
		{Group: "infrastructure.cluster.x-k8s.io", Version: "v1beta2", Kind: "AWSMachine"},
		{Group: "cluster.x-k8s.io", Version: "v1beta2", Kind: "Cluster"},
		{Group: "cluster.x-k8s.io", Version: "v1beta2", Kind: "Machine"},
	} {
		if _, ok := cat.Lookup(gvk); !ok {
			t.Errorf("catalog lacks %v", gvk)
		}
	}
	for name, sum := range p.Hashes {
		if len(sum) != 64 {
			t.Errorf("%s: hash %q", name, sum)
		}
	}
	if _, ok := p.Hashes["sigs.k8s.io/cluster-api@v1.13.4/config/crd/bases/cluster.x-k8s.io_clusters.yaml"]; !ok {
		t.Errorf("the Cluster CRD is not among the hashed documents: %v", p.SortedHashes())
	}
}

// TestExternalCAPASupportReportIsCurrent runs arch extract on the pinned
// module and checks that the committed support report matches byte for
// byte. The report is the survey of ADR-0014; each increment that closes a
// gap regenerates it with
// arch --project testdata/external/capa/project.yaml --out testdata/external/capa/generated extract.
func TestExternalCAPASupportReportIsCurrent(t *testing.T) {
	loadCAPA(t)
	// Until the gaps close, extract exits non-zero because the report lists
	// unsupported constructs; any other failure is a test failure.
	out, err := extractTo(t, filepath.Join(capaDir, "project.yaml"))
	if err != nil && !strings.Contains(err.Error(), "unsupported constructs") {
		t.Fatalf("extraction failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(out, supportFile))
	if err != nil {
		t.Fatal(err)
	}
	committed := filepath.Join(capaDir, "generated", supportFile)
	want, err := os.ReadFile(committed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale; regenerate it with arch --project project.yaml --out generated extract\ngot:\n%s", committed, got)
	}
	s := readSupport(t, out)
	if len(s.Included) != 5 {
		t.Fatalf("expected the five reconcilers of the controllers package, got %+v", s.Included)
	}
	for _, item := range append(s.Unsupported, s.Unresolved...) {
		if !strings.HasPrefix(item.Location.File, "controllers/") || item.Location.Line == 0 {
			t.Fatalf("finding is not located relative to the module root: %+v", item)
		}
	}
}

// TestExternalCAPAManagedCluster models the AWSManagedCluster reconciler
// of the pinned module from the committed abstraction and declarations
// (managed.yaml, ADR-0015): extract and generate pass in strict mode, the
// four other reconcilers of the package are summarized as not selected,
// and arch check samples the model where Quint is installed.
func TestExternalCAPAManagedCluster(t *testing.T) {
	loadCAPA(t)
	projectPath := filepath.Join(capaDir, "managed.yaml")
	out := t.TempDir()
	var stdout, stderr bytes.Buffer
	for _, command := range []string{"extract", "generate"} {
		stdout.Reset()
		stderr.Reset()
		if err := run([]string{"--strict", "--project", projectPath, "--out", out, command}, &stdout, &stderr); err != nil {
			t.Fatalf("arch %s: %v\n%s", command, err, stderr.String())
		}
	}
	s := readSupport(t, out)
	if len(s.Unsupported) != 0 || len(s.Unresolved) != 0 {
		t.Fatalf("extract left %+v %+v", s.Unsupported, s.Unresolved)
	}
	notSelected, watches := 0, 0
	for _, item := range s.Summarized {
		if item.Reason == "not selected by spec.reconcilers" {
			notSelected++
		}
	}
	for _, item := range s.Included {
		if item.Kind == "watch" {
			watches++
		}
	}
	if notSelected != 4 || watches != 3 {
		t.Fatalf("%d reconcilers not selected and %d watches, want 4 and 3: %+v", notSelected, watches, s)
	}
	for _, name := range []string{"readCluster_noOwner", "ensurePaused_patched", "patchManagedCluster_ok"} {
		b, err := os.ReadFile(filepath.Join(out, "model.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "name: "+name) {
			t.Fatalf("the model has no action %s", name)
		}
	}
	if os.Getenv("QUINT_BIN") == "" {
		t.Skip("QUINT_BIN unset")
	}
	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"--strict", "--project", projectPath, "--out", out, "check"}, &stdout, &stderr); err != nil || !strings.Contains(stdout.String(), "check passed") {
		t.Fatalf("arch check: %v\n%s%s", err, stdout.String(), stderr.String())
	}
}

// TestExternalCAPACluster models the AWSCluster reconciler of the pinned
// module from cluster.yaml: the AWS service calls are external effects
// (ARCH-13), the scope's patches are declared writes, the helpers it calls
// inline, and the statements the model does not read are declared outside.
// Extract and generate pass in strict mode and arch check samples the model
// where Quint is installed.
func TestExternalCAPACluster(t *testing.T) {
	loadCAPA(t)
	projectPath := filepath.Join(capaDir, "cluster.yaml")
	out := t.TempDir()
	var stdout, stderr bytes.Buffer
	for _, command := range []string{"extract", "generate"} {
		stdout.Reset()
		stderr.Reset()
		if err := run([]string{"--strict", "--project", projectPath, "--out", out, command}, &stdout, &stderr); err != nil {
			t.Fatalf("arch %s: %v\n%s", command, err, stderr.String())
		}
	}
	s := readSupport(t, out)
	if len(s.Unsupported) != 0 || len(s.Unresolved) != 0 {
		t.Fatalf("extract left %+v %+v", s.Unsupported, s.Unresolved)
	}
	b, err := os.ReadFile(filepath.Join(out, "model.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"readCluster_noOwner", "ensurePaused_patched", "reconcileNetwork_error", "deleteBastion_ok", "garbageCollect_ok", "patchAWSCluster_1_ok", "patchAWSCluster_2_ok"} {
		if !strings.Contains(string(b), "name: "+name) {
			t.Fatalf("the model has no action %s", name)
		}
	}
	if os.Getenv("QUINT_BIN") == "" {
		t.Skip("QUINT_BIN unset")
	}
	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"--strict", "--project", projectPath, "--out", out, "check"}, &stdout, &stderr); err != nil || !strings.Contains(stdout.String(), "check passed") {
		t.Fatalf("arch check: %v\n%s%s", err, stdout.String(), stderr.String())
	}
	// The replay drives the reconciler through the sampled traces with the
	// helper shapes observed (ADR-0017). The five service calls on concrete
	// types stay unobserved, so the report is incomplete, not failed.
	t.Setenv(libraryEnv, filepath.Join("..", ".."))
	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"--project", projectPath, "--out", out, "replay"}, &stdout, &stderr); err != nil {
		t.Fatalf("arch replay: %v\n%s%s", err, stdout.String(), stderr.String())
	}
	v := readVerification(t, filepath.Join(out, replayReport))
	if v.Result != report.Incomplete || v.Replay == nil || v.Replay.Pinned+v.Replay.Contained != v.Traces || len(v.Findings) != 1 || v.Findings[0].Category != report.CategoryUnsupported {
		t.Fatalf("replay %s: %d traces, replay %+v, findings %+v", v.Result, v.Traces, v.Replay, v.Findings)
	}
}

// TestExternalCAPASystem composes the two modelled reconcilers over one
// Cluster (system.yaml): the Cluster API core and the EKS control plane are
// boundaries that provide the Cluster and the control plane, the three
// bindings derive from the controllers' reads (ADR-0010), extract and
// generate pass in strict mode and arch check samples the composed model
// where Quint is installed.
func TestExternalCAPASystem(t *testing.T) {
	loadCAPA(t)
	projectPath := filepath.Join(capaDir, "system.yaml")
	out := t.TempDir()
	var stdout, stderr bytes.Buffer
	for _, command := range []string{"extract", "generate"} {
		stdout.Reset()
		stderr.Reset()
		if err := run([]string{"--strict", "--project", projectPath, "--out", out, command}, &stdout, &stderr); err != nil {
			t.Fatalf("arch %s: %v\n%s", command, err, stderr.String())
		}
	}
	var composed compositionDoc
	if err := krm.ReadResult(filepath.Join(out, compositionFile), compositionKind, &composed); err != nil {
		t.Fatal(err)
	}
	links := map[string]bool{}
	for _, l := range composed.Links {
		links[l.From+" -> "+l.To] = true
	}
	for _, want := range []string{
		"clusterapi.cluster -> awscluster.cluster_v1beta2_cluster_x_k8s_io",
		"clusterapi.cluster -> awsmanagedcluster.cluster_v1beta2_cluster_x_k8s_io",
		"ekscontrolplane.controlPlane -> awsmanagedcluster.awsmanagedcontrolplane_v1beta2_controlplane_cluster_x_k8s_io",
	} {
		if !links[want] {
			t.Fatalf("binding %s missing in %+v", want, composed.Links)
		}
	}
	if os.Getenv("QUINT_BIN") == "" {
		t.Skip("QUINT_BIN unset")
	}
	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"--strict", "--project", projectPath, "--out", out, "check"}, &stdout, &stderr); err != nil || !strings.Contains(stdout.String(), "check passed") {
		t.Fatalf("arch check: %v\n%s%s", err, stdout.String(), stderr.String())
	}
}
