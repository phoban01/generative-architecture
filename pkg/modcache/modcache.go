// Package modcache locates pinned module versions in the Go module cache.
//
// A project may pin an upstream module by version (ADR-0014). Its source is
// then read from the module cache, which the go command fills and verifies
// against go.sum, and never fetched by arch (EXT-5). The cache is immutable,
// so a module version is identified by its zip hash (the h1: line of
// go.sum) and its files need no hash of their own.
package modcache

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// pinned matches <module>@<version>/<path>: a file inside a pinned module.
var pinned = regexp.MustCompile(`^([^@/\s]+(?:/[^@/\s]+)*)@(v[^/\s]+)/(.+)$`)

var (
	cacheOnce sync.Once
	cacheDir  string
	cacheErr  error
)

// Root returns the module cache directory, GOMODCACHE as the go command
// resolves it.
func Root() (string, error) {
	cacheOnce.Do(func() {
		cmd := exec.Command("go", "env", "GOMODCACHE")
		out, err := cmd.Output()
		if err != nil {
			cacheErr = fmt.Errorf("go env GOMODCACHE: %w", err)
			return
		}
		cacheDir = string(bytes.TrimSpace(out))
		if cacheDir == "" {
			cacheErr = fmt.Errorf("go env GOMODCACHE is empty")
		}
	})
	return cacheDir, cacheErr
}

// Check validates a module path and version pair: a well-formed path, a
// canonical semantic version and a major version that matches the path.
func Check(path, version string) error {
	if err := module.CheckPath(path); err != nil {
		return err
	}
	if !semver.IsValid(version) || semver.Canonical(version) != version {
		return fmt.Errorf("module %s: version %q must be a canonical semantic version such as v1.2.3", path, version)
	}
	_, pathMajor, _ := module.SplitPathVersion(path)
	if err := module.CheckPathMajor(version, pathMajor); err != nil {
		return fmt.Errorf("module %s: %w", path, err)
	}
	return nil
}

// Dir returns the directory of a module version in the cache. A module that
// is not in the cache is an error that names the command to fetch it; arch
// never fetches.
func Dir(path, version string) (string, error) {
	if err := Check(path, version); err != nil {
		return "", err
	}
	root, err := Root()
	if err != nil {
		return "", err
	}
	escaped, err := module.EscapePath(path)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, filepath.FromSlash(escaped)+"@"+version)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("module %s@%s is not in the module cache; run: go mod download %s@%s", path, version, path, version)
	}
	return dir, nil
}

// Sum returns the zip hash (h1:...) the cache recorded for a module version,
// the value go.sum carries for it.
func Sum(path, version string) (string, error) {
	if err := Check(path, version); err != nil {
		return "", err
	}
	root, err := Root()
	if err != nil {
		return "", err
	}
	escaped, err := module.EscapePath(path)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(root, "cache", "download", filepath.FromSlash(escaped), "@v", version+".ziphash"))
	if err != nil {
		return "", fmt.Errorf("module %s@%s has no zip hash in the module cache; run: go mod download %s@%s", path, version, path, version)
	}
	sum := strings.TrimSpace(string(b))
	if !strings.HasPrefix(sum, "h1:") {
		return "", fmt.Errorf("module %s@%s: unexpected zip hash %q", path, version, sum)
	}
	return sum, nil
}

// Split parses <module>@<version>/<path>. ok is false for any other string,
// such as a path relative to a directory.
func Split(ref string) (path, version, file string, ok bool) {
	m := pinned.FindStringSubmatch(ref)
	if m == nil {
		return "", "", "", false
	}
	return m[1], m[2], m[3], true
}

// Resolve returns the file a document reference names: a file inside a
// pinned module for <module>@<version>/<path>, else the path joined to base.
func Resolve(base, ref string) (string, error) {
	path, version, file, ok := Split(ref)
	if !ok {
		return filepath.Join(base, filepath.FromSlash(ref)), nil
	}
	dir, err := Dir(path, version)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(file, "../") || strings.Contains(file, "/../") {
		return "", fmt.Errorf("%s: path must stay inside the module", ref)
	}
	return filepath.Join(dir, filepath.FromSlash(file)), nil
}
