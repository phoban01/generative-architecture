package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/abstraction"
	"github.com/phoban01/generative-architecture/pkg/project"
	"github.com/phoban01/generative-architecture/pkg/report"
)

// cronJobDir holds the pinned kubebuilder CronJob tutorial controller
// (Checkpoint B). PIN.md records its source and pin.
const cronJobDir = "../../testdata/external/cronjob"

// updateExternal rewrites the committed pipeline report of the pinned
// controller instead of comparing it.
var updateExternal = flag.Bool("update-external", false, "rewrite testdata/external/cronjob/report.yaml")

// TestExternalCronJobPinned checks that every copied upstream file still
// has the hash recorded at the pin, so nobody edits the upstream source.
func TestExternalCronJobPinned(t *testing.T) {
	f, err := os.Open(filepath.Join(cronJobDir, "upstream.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	s := bufio.NewScanner(f)
	for s.Scan() {
		want, name, ok := strings.Cut(s.Text(), "  ")
		if !ok {
			t.Fatalf("malformed checksum line %q", s.Text())
		}
		b, err := os.ReadFile(filepath.Join(cronJobDir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != want {
			t.Errorf("%s differs from the pinned upstream file: sha256 %s, want %s", name, got, want)
		}
		n++
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("upstream.sha256 lists no files")
	}
}

// TestExternalCronJobBuilds builds the pinned controller as its own module
// from the local module cache only. CI fills the cache with go mod download
// before the tests run, because the runner starts empty.
func TestExternalCronJobBuilds(t *testing.T) {
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = cronJobDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOFLAGS=-mod=readonly")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build in %s: %v\n%s\nif modules are missing, run go mod download in that directory first", cronJobDir, err, out)
	}
}

// TestExternalCronJobProject loads the project document of the pinned
// controller and checks that it resolves the separate module.
func TestExternalCronJobProject(t *testing.T) {
	p, err := project.Load(filepath.Join(cronJobDir, "project.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.Abs(cronJobDir)
	if err != nil {
		t.Fatal(err)
	}
	if p.Root != want || p.Spec.Module != "tutorial.kubebuilder.io/project" {
		t.Fatalf("project resolved module %s at %s, want %s", p.Spec.Module, p.Root, want)
	}
	if _, err := p.LoadCatalog(); err != nil {
		t.Fatal(err)
	}
}

// TestExternalCronJobSupportReportIsCurrent runs arch extract on the pinned
// controller and checks that the committed support report and IR match it
// byte for byte. Since ADR-0013 the controller extracts: the report lists
// no unsupported and no unresolved construct.
func TestExternalCronJobSupportReportIsCurrent(t *testing.T) {
	out, err := extractTo(t, filepath.Join(cronJobDir, "project.yaml"))
	if err != nil {
		t.Fatalf("extraction failed: %v", err)
	}
	for _, name := range []string{supportFile, irFile} {
		got, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		committed := filepath.Join(cronJobDir, "generated", name)
		want, err := os.ReadFile(committed)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s is stale; regenerate it with arch --project project.yaml --out generated extract\ngot:\n%s", committed, got)
		}
	}
	s := readSupport(t, out)
	if len(s.Unsupported) != 0 || len(s.Unresolved) != 0 {
		t.Fatalf("the controller no longer extracts: %+v %+v", s.Unsupported, s.Unresolved)
	}
}

// TestExternalCronJobAbstraction loads the abstraction document an adopter
// wrote for the pinned controller. Every abstracted resource must be in the
// project's catalog, and the declared controller's key must name an
// abstracted object.
func TestExternalCronJobAbstraction(t *testing.T) {
	p, err := project.Load(filepath.Join(cronJobDir, "project.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	abs, err := abstraction.Load(filepath.Join(p.Dir, p.Spec.Abstraction))
	if err != nil {
		t.Fatal(err)
	}
	cat, err := p.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	objects := map[string]bool{}
	for _, r := range abs.Spec.Resources {
		if _, ok := cat.Lookup(r.GVK); !ok {
			t.Errorf("abstracted resource %s is not in the catalog", r.GVK)
		}
		for _, o := range r.Objects {
			objects[o.ID] = true
		}
	}
	decl, ok := p.Spec.Controller("CronJobReconciler")
	if !ok {
		t.Fatal("project.yaml declares no CronJobReconciler controller")
	}
	if !objects[decl.Key] {
		t.Errorf("controller key %q names no abstracted object", decl.Key)
	}
}

// TestExternalCronJobPipelineReport runs extract and generate on the pinned
// controller through the CLI. Since ADR-0013 the controller extracts and
// generates: every construct is read, declared a choice, pure or outside,
// or selected by the abstraction. No replay adapter generates, because the
// controller reads a clock the replay does not inject, so replay cannot
// run. The test turns the run into a VerificationReport and compares it
// with the committed report.yaml: the result is incomplete for that one
// reason. arch check needs Quint and runs in TestExternalCronJobCheck.
// Rewrite the file with go test ./cmd/arch -run TestExternalCronJobPipelineReport -update-external.
func TestExternalCronJobPipelineReport(t *testing.T) {
	projectPath := filepath.Join(cronJobDir, "project.yaml")
	out := t.TempDir()
	var stdout, stderr bytes.Buffer
	if err := run([]string{"--project", projectPath, "--out", out, "extract"}, &stdout, &stderr); err != nil {
		t.Fatalf("arch extract: %v\n%s", err, stderr.String())
	}
	s := readSupport(t, out)
	if len(s.Unsupported) != 0 || len(s.Unresolved) != 0 {
		t.Fatalf("extract left %d unsupported and %d unresolved constructs: %+v %+v", len(s.Unsupported), len(s.Unresolved), s.Unsupported, s.Unresolved)
	}
	stderr.Reset()
	if err := run([]string{"--project", projectPath, "--out", out, "generate"}, &stdout, &stderr); err != nil {
		t.Fatalf("arch generate: %v\n%s", err, stderr.String())
	}
	const noAdapter = "no replay adapter: a controller with choices or outside statements reads values the replay does not inject yet (ADR-0012, ADR-0013)"
	if !strings.Contains(stdout.String()+stderr.String(), noAdapter) {
		t.Fatalf("arch generate did not report the missing adapter:\n%s%s", stdout.String(), stderr.String())
	}
	for _, name := range []string{irFile, specFile, "Model.qnt", "process.yaml", "receipts.yaml"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Fatalf("arch generate wrote no %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(out, adapterDir)); !os.IsNotExist(err) {
		t.Fatalf("an adapter was generated: %v", err)
	}
	findings := []report.Finding{{Category: report.CategoryUnsupported, Message: "arch replay: not run: " + noAdapter}}

	p, err := project.Load(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	hashes := map[string]string{}
	for name, sum := range p.Hashes {
		hashes[filepath.ToSlash(name)] = sum
	}
	for _, name := range []string{"internal/controller/cronjob_controller.go", "generated/" + supportFile, "generated/" + irFile} {
		b, err := os.ReadFile(filepath.Join(cronJobDir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		hashes[name] = fmt.Sprintf("%x", sha256.Sum256(b))
	}
	v := report.Verification{
		Name:        p.Name,
		Mode:        report.ModeInventory,
		Scope:       "the unmodified controller extracts and generates a model; arch check samples it where Quint is installed, and replay did not run because no adapter generates for a controller with choices or outside statements",
		InputHashes: hashes,
		Findings:    findings,
	}
	if got := v.Conclude(); got != report.Incomplete {
		t.Fatalf("pipeline result %s, want %s", got, report.Incomplete)
	}
	gotPath := filepath.Join(out, checkReport)
	if err := v.Write(gotPath); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatal(err)
	}
	committed := filepath.Join(cronJobDir, checkReport)
	if *updateExternal {
		if err := os.WriteFile(committed, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(committed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale; rerun with -update-external\ngot:\n%s", committed, got)
	}
}

// TestExternalCronJobCheck samples the generated CronJob model with Quint:
// the first model of a controller that was not written for the extractor.
func TestExternalCronJobCheck(t *testing.T) {
	if os.Getenv("QUINT_BIN") == "" {
		t.Skip("QUINT_BIN unset")
	}
	projectPath := filepath.Join(cronJobDir, "project.yaml")
	out := t.TempDir()
	var stdout, stderr bytes.Buffer
	for _, command := range []string{"extract", "generate", "check"} {
		stdout.Reset()
		stderr.Reset()
		if err := run([]string{"--project", projectPath, "--out", out, command}, &stdout, &stderr); err != nil {
			t.Fatalf("arch %s: %v\n%s", command, err, stderr.String())
		}
	}
	if !strings.Contains(stdout.String(), "check passed") {
		t.Fatalf("arch check:\n%s%s", stdout.String(), stderr.String())
	}
}

// generatedDir is the default --out directory.
const generatedDir = "generated"

// copyTree copies a file or a directory tree.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}
