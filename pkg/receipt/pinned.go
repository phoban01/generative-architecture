package receipt

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"

	"github.com/phoban01/generative-architecture/pkg/modcache"
)

// CollectPinned records the closure of a project whose module is pinned in
// the Go module cache (ADR-0014). dir is the project document directory and
// Root of the receipt. The extra paths are the project documents, relative
// to dir or written <module>@<version>/<path>; each is hashed and owned.
// The pinned module's files are identified by the zip hash the cache
// recorded for the version, so none of them is listed.
func CollectPinned(dir, module, version string, patterns, extra []string, tools map[string]string) (Receipt, error) {
	if module == "" || version == "" {
		return Receipt{}, fmt.Errorf("receipt: module and version are required")
	}
	if len(patterns) == 0 {
		return Receipt{}, fmt.Errorf("receipt: at least one package is required")
	}
	if err := checkTools(tools); err != nil {
		return Receipt{}, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Receipt{}, err
	}
	sum, err := modcache.Sum(module, version)
	if err != nil {
		return Receipt{}, fmt.Errorf("receipt: %w", err)
	}
	r := Receipt{Root: abs, Module: module, Version: version, ModuleSum: sum, Packages: append([]string(nil), patterns...), Extra: append([]string(nil), extra...), Tools: map[string]string{}}
	for name, v := range tools {
		r.Tools[name] = v
	}
	seen := map[string]bool{}
	for _, rel := range extra {
		if rel == "" || filepath.IsAbs(rel) {
			return Receipt{}, fmt.Errorf("receipt: extra path %q must be relative to the root", rel)
		}
		full, err := modcache.Resolve(abs, rel)
		if err != nil {
			return Receipt{}, fmt.Errorf("receipt: %w", err)
		}
		clean := path.Clean(filepath.ToSlash(rel))
		r.Owned = append(r.Owned, clean)
		info, err := os.Stat(full)
		if err != nil {
			return Receipt{}, fmt.Errorf("receipt: %w", err)
		}
		if !info.IsDir() {
			if err := r.addFile(clean, full, seen); err != nil {
				return Receipt{}, err
			}
			continue
		}
		err = filepath.WalkDir(full, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.Type().IsRegular() {
				return nil
			}
			sub, err := filepath.Rel(full, p)
			if err != nil {
				return err
			}
			return r.addFile(path.Join(clean, filepath.ToSlash(sub)), p, seen)
		})
		if err != nil {
			return Receipt{}, fmt.Errorf("receipt: %w", err)
		}
	}
	sort.Strings(r.Owned)
	sort.Slice(r.Files, func(i, j int) bool { return r.Files[i].Path < r.Files[j].Path })
	return r, nil
}

func (r *Receipt) addFile(rel, full string, seen map[string]bool) error {
	if seen[rel] {
		return nil
	}
	seen[rel] = true
	b, err := os.ReadFile(full)
	if err != nil {
		return fmt.Errorf("receipt: %w", err)
	}
	r.Files = append(r.Files, File{Path: rel, SHA256: fmt.Sprintf("%x", sha256.Sum256(b))})
	return nil
}

// Pinned reports whether the receipt identifies its module by a version in
// the module cache.
func (r Receipt) Pinned() bool { return r.Version != "" }

// pin names the pinned module version, the path a module sum drift reports.
func (r Receipt) pin() string { return r.Module + "@" + r.Version }

// existsRef reports whether an extra path, relative to root or inside a
// pinned module, still exists.
func existsRef(root, rel string) bool {
	full, err := modcache.Resolve(root, rel)
	return err == nil && exists(full)
}
