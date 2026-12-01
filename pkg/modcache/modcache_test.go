package modcache

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

// dependency returns the version of a module this repository requires, so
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

func TestDirAndSumOfACachedModule(t *testing.T) {
	const path = "sigs.k8s.io/controller-runtime"
	version := dependency(t, path)
	dir, err := Dir(path, version)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatalf("module directory %s has no go.mod: %v", dir, err)
	}
	sum, err := Sum(path, version)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sum, "h1:") {
		t.Fatalf("sum %q", sum)
	}
	resolved, err := Resolve(t.TempDir(), path+"@"+version+"/go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if resolved != filepath.Join(dir, "go.mod") {
		t.Fatalf("resolved %s", resolved)
	}
}

func TestResolveRelativeAndRejectsEscapes(t *testing.T) {
	base := t.TempDir()
	got, err := Resolve(base, "catalog/x.yaml")
	if err != nil || got != filepath.Join(base, "catalog", "x.yaml") {
		t.Fatalf("got %s, %v", got, err)
	}
	version := dependency(t, "sigs.k8s.io/controller-runtime")
	if _, err := Resolve(base, "sigs.k8s.io/controller-runtime@"+version+"/../other/go.mod"); err == nil {
		t.Fatal("escape accepted")
	}
}

func TestMissingModuleNamesTheDownloadCommand(t *testing.T) {
	_, err := Dir("example.org/absent", "v1.2.3")
	if err == nil || !strings.Contains(err.Error(), "go mod download example.org/absent@v1.2.3") {
		t.Fatalf("got %v", err)
	}
	if _, err := Sum("example.org/absent", "v1.2.3"); err == nil {
		t.Fatal("sum of an absent module")
	}
}

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		path, version string
		ok            bool
	}{
		{"sigs.k8s.io/cluster-api-provider-aws/v2", "v2.13.1", true},
		{"sigs.k8s.io/cluster-api-provider-aws/v2", "v1.13.1", false},
		{"sigs.k8s.io/cluster-api", "1.13.4", false},
		{"sigs.k8s.io/cluster-api", "v1.13", false},
		{"not a module", "v1.0.0", false},
	} {
		if err := Check(tc.path, tc.version); (err == nil) != tc.ok {
			t.Errorf("Check(%s, %s) = %v, want ok=%v", tc.path, tc.version, err, tc.ok)
		}
	}
}

func TestSplit(t *testing.T) {
	path, version, file, ok := Split("sigs.k8s.io/cluster-api@v1.13.4/config/crd/bases/cluster.x-k8s.io_clusters.yaml")
	if !ok || path != "sigs.k8s.io/cluster-api" || version != "v1.13.4" || file != "config/crd/bases/cluster.x-k8s.io_clusters.yaml" {
		t.Fatalf("got %s %s %s %v", path, version, file, ok)
	}
	for _, ref := range []string{"catalog/x.yaml", "x@y", "a@v1/", "@v1/x"} {
		if _, _, _, ok := Split(ref); ok {
			t.Errorf("%q split as a pinned reference", ref)
		}
	}
}
