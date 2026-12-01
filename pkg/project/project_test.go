package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/ir"
)

func TestLoadReferenceSystem(t *testing.T) {
	p, err := Load("../../examples/refsystem/project.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "refsystem" || p.Spec.Module != "github.com/phoban01/generative-architecture" || len(p.Spec.Packages) != 4 || p.Spec.Runtime.Profile != "controller-runtime" {
		t.Fatalf("unexpected document %+v", p.Spec)
	}
	if p.Spec.Bounds["maxInvocations"] != 4 {
		t.Fatalf("bounds %v", p.Spec.Bounds)
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if p.Root != root {
		t.Fatalf("module root %s, want %s", p.Root, root)
	}
	want := []string{"abstraction.yaml", "boundaries/flux/kustomization.yaml", "config/crd/refsystem.example.org_backups.yaml", "config/crd/refsystem.example.org_databases.yaml", "config/crd/refsystem.example.org_tenants.yaml", "config/discovery/builtin.json", "project.yaml"}
	got := p.SortedHashes()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("hashed %v, want %v", got, want)
	}
	for _, name := range got {
		if len(p.Hashes[name]) != 64 {
			t.Fatalf("%s: hash %q", name, p.Hashes[name])
		}
	}
	c, err := p.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	// Three CRDs and four built-in kinds.
	if len(c.Entries()) != 7 {
		t.Fatalf("catalog %v", c.Entries())
	}
	if e, ok := c.Lookup(ir.GVK{Group: "refsystem.example.org", Version: "v1alpha1", Kind: "Backup"}); !ok || e.GVR.Resource != "backups" {
		t.Fatalf("Backup entry %+v %v", e, ok)
	}
}

const good = `apiVersion: architecture.local/v1alpha1
kind: Project
metadata:
  name: sample
spec:
  module: example.org/sample
  packages: [./controllers]
  catalog:
    discovery: [discovery.json]
  constraints: [constraints.yaml]
  bounds: {maxInvocations: 2}
`

func writeSample(t *testing.T, doc string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{"go.mod": "module example.org/sample\n\ngo 1.25\n", "discovery.json": "[]", "constraints.yaml": "unused: true\n", "project.yaml": doc} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "controllers"), 0755); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "project.yaml")
}

func TestLoadResolvesRelativeToDocumentAndModule(t *testing.T) {
	path := writeSample(t, good)
	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if p.Root != filepath.Dir(path) || p.Dir != filepath.Dir(path) {
		t.Fatalf("root %s dir %s", p.Root, p.Dir)
	}
	if len(p.Hashes) != 3 || p.Hashes["discovery.json"] == "" {
		t.Fatalf("hashes %v", p.Hashes)
	}
	if got := p.Paths(); len(got) != 2 || got[1] != filepath.Join(p.Dir, "constraints.yaml") {
		t.Fatalf("paths %v", got)
	}
}

func TestLoadFailures(t *testing.T) {
	cases := map[string]struct {
		doc, want string
	}{
		"missing package":    {strings.Replace(good, "./controllers", "./missing", 1), "missing"},
		"absolute package":   {strings.Replace(good, "./controllers", "/controllers", 1), "relative pattern"},
		"escaping package":   {strings.Replace(good, "./controllers", "./../x", 1), "relative pattern"},
		"missing document":   {strings.Replace(good, "discovery.json", "absent.json", 1), "absent.json"},
		"escaping document":  {strings.Replace(good, "constraints.yaml", "../constraints.yaml", 1), "inside its directory"},
		"wrong module":       {strings.Replace(good, "example.org/sample", "example.org/other", 1), "declares example.org/sample"},
		"invalid module":     {strings.Replace(good, "example.org/sample", "not a module", 1), "invalid module"},
		"no packages":        {strings.Replace(good, "packages: [./controllers]", "packages: []", 1), "at least one package"},
		"duplicate package":  {strings.Replace(good, "packages: [./controllers]", "packages: [./controllers, ./controllers]", 1), "twice"},
		"non-positive bound": {strings.Replace(good, "maxInvocations: 2", "maxInvocations: 0", 1), "positive"},
		"bad bound name":     {strings.Replace(good, "maxInvocations: 2", "max-invocations: 2", 1), "identifier"},
		"unknown field":      {good + "  extra: true\n", "extra"},
		"wrong kind":         {strings.Replace(good, "kind: Project", "kind: Abstraction", 1), "expected"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeSample(t, tc.doc))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want error containing %q", err, tc.want)
			}
		})
	}
}

// TestLoadPinnedModule reads a project whose module is pinned in the module
// cache: the root is the cache directory, and a catalog source may name a
// file in a module (ADR-0014).
func TestLoadPinnedModule(t *testing.T) {
	const module = "sigs.k8s.io/controller-runtime"
	version := dependency(t, module)
	doc := strings.NewReplacer(
		"module: example.org/sample", "module: "+module+"\n  version: "+version,
		"packages: [./controllers]", "packages: [./pkg/client]",
		"constraints: [constraints.yaml]", "constraints: [constraints.yaml, "+module+"@"+version+"/go.mod]",
	).Replace(good)
	path := writeSample(t, doc)
	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Pinned() || p.Dir != filepath.Dir(path) || p.Root == p.Dir || !strings.HasSuffix(p.Root, "controller-runtime@"+version) {
		t.Fatalf("root %s dir %s", p.Root, p.Dir)
	}
	if !strings.HasPrefix(p.ModuleSum, "h1:") {
		t.Fatalf("module sum %q", p.ModuleSum)
	}
	pinnedFile := module + "@" + version + "/go.mod"
	if len(p.Hashes) != 4 || len(p.Hashes[pinnedFile]) != 64 {
		t.Fatalf("hashes %v", p.Hashes)
	}
	if got := p.Paths(); len(got) != 3 || got[2] != filepath.Join(p.Root, "go.mod") {
		t.Fatalf("paths %v", got)
	}
	for name, tc := range map[string]struct{ doc, want string }{
		"absent version":   {strings.Replace(doc, "version: "+version, "version: v0.0.1-absent", 1), "go mod download"},
		"bad version":      {strings.Replace(doc, "version: "+version, "version: "+strings.TrimPrefix(version, "v"), 1), "invalid version"},
		"missing package":  {strings.Replace(doc, "./pkg/client", "./pkg/absent", 1), "absent"},
		"escaping pinned":  {strings.Replace(doc, version+"/go.mod", version+"/../x/go.mod", 1), "inside the module"},
		"absent in module": {strings.Replace(doc, version+"/go.mod", version+"/absent.yaml", 1), "absent.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeSample(t, tc.doc))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want error containing %q", err, tc.want)
			}
		})
	}
}

// dependency returns the version this repository requires of a module.
func dependency(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == path {
			return fields[1]
		}
	}
	t.Fatalf("go.mod does not require %s", path)
	return ""
}
