package receipt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

// dependency returns the version this repository requires of a module, so
// the tests use a module the cache holds after go mod download.
func dependency(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	f, err := modfile.Parse("go.mod", b, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range f.Require {
		if r.Mod.Path == path {
			return r.Mod.Version
		}
	}
	t.Fatalf("go.mod does not require %s", path)
	return ""
}

func TestCollectPinnedRecordsDocumentsAndModuleSum(t *testing.T) {
	const module = "sigs.k8s.io/controller-runtime"
	version := dependency(t, module)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "project.yaml"), []byte("kind: Project\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "catalog"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "catalog", "a.json"), []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	pinnedFile := module + "@" + version + "/go.mod"
	extra := []string{"project.yaml", "catalog", pinnedFile}
	r, err := CollectPinned(dir, module, version, []string{"./pkg/client"}, extra, tools)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Pinned() || r.Version != version || !strings.HasPrefix(r.ModuleSum, "h1:") {
		t.Fatalf("pin not recorded: %+v", r)
	}
	if len(r.Files) != 3 || !has(r, "project.yaml") || !has(r, "catalog/a.json") || !has(r, pinnedFile) {
		t.Fatalf("files %+v", r.Files)
	}
	if strings.Join(r.Owned, ",") != "catalog,project.yaml,"+pinnedFile {
		t.Fatalf("owned %v", r.Owned)
	}
	path := filepath.Join(t.TempDir(), "receipts.yaml")
	if err := Write(path, "pinned", r); err != nil {
		t.Fatal(err)
	}
	back, err := Read(path, dir)
	if err != nil {
		t.Fatal(err)
	}
	if back.Version != version || back.ModuleSum != r.ModuleSum {
		t.Fatalf("read back %+v", back)
	}
	drift, err := Verify(back)
	if err != nil {
		t.Fatal(err)
	}
	if len(drift) != 0 {
		t.Fatalf("unexpected drift %+v", drift)
	}
	if err := os.WriteFile(filepath.Join(dir, "project.yaml"), []byte("kind: Project\nspec: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	drift, err = Verify(back)
	if err != nil {
		t.Fatal(err)
	}
	if len(drift) != 1 || drift[0].Kind != Changed || drift[0].Path != "project.yaml" || drift[0].Scope != ScopeOwned {
		t.Fatalf("drift %+v", drift)
	}
	other := back
	other.ModuleSum = "h1:other"
	if d := Compare(other, back); len(d) != 1 || d[0].Kind != Changed || d[0].Path != module+"@"+version || d[0].Scope != ScopeLibrary {
		t.Fatalf("module sum drift %+v", d)
	}
}

func TestCollectPinnedRejectsAbsentModule(t *testing.T) {
	_, err := CollectPinned(t.TempDir(), "example.org/absent", "v1.2.3", []string{"./..."}, nil, tools)
	if err == nil || !strings.Contains(err.Error(), "go mod download") {
		t.Fatalf("got %v", err)
	}
}
