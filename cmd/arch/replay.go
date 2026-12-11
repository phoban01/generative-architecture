package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/phoban01/generative-architecture/pkg/composition"
	"github.com/phoban01/generative-architecture/pkg/conformance"
	"github.com/phoban01/generative-architecture/pkg/report"
)

// noAdapter is the unsupported finding of a replay without a generated
// adapter: arch replays the traces against the generated model only.
const noAdapter = "no adapter: arch generate wrote no replay adapter under %s, so the traces were replayed against the generated model only; arch generate says why"

// runReplay replays saved ITF traces (by default those arch check sampled)
// against the generated model: every state must be the CEL successor of
// the one before and satisfy the properties. When arch generate wrote a
// replay adapter, it builds the adapter in the project's module and
// replays the traces through the implementation as well. It writes the
// categorized VerificationReport to <out>/replay.yaml.
func runReplay(g globals, args []string) error {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	fs.SetOutput(g.stderr)
	glob := fs.String("traces", "", "glob of ITF traces to replay (default <out>/traces/*.itf.json)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("arch replay: unexpected arguments %v", fs.Args())
	}
	if *glob == "" {
		*glob = filepath.Join(g.out, tracesDir, "*.itf.json")
	}
	paths, err := filepath.Glob(*glob)
	if err != nil {
		return fmt.Errorf("arch replay: %w", err)
	}
	if len(paths) == 0 {
		return fmt.Errorf("arch replay: no traces match %s; run arch check first or pass --traces", *glob)
	}
	sort.Strings(paths)
	ev, findings, err := loadEvidence(g)
	if err != nil {
		return fmt.Errorf("arch replay: %w", err)
	}
	adapter := filepath.Join(g.out, adapterDir, adapterMain)
	_, adapterErr := os.Stat(adapter)
	hasAdapter := adapterErr == nil
	scope := fmt.Sprintf("replay of %d saved traces against the generated model; no implementation replay", len(paths))
	if hasAdapter {
		scope = fmt.Sprintf("replay of %d saved traces against the generated model and through the implementation, driven by the generated adapter", len(paths))
	}
	v := ev.verification(scope, map[string]string{"go": runtime.Version()})
	v.Bindings, v.Protocols = composition.ReportSections(ev.links, nil, nil)
	v.Findings = findings
	if len(findings) == 0 {
		for _, p := range paths {
			name := filepath.Base(p)
			b, err := os.ReadFile(p)
			if err != nil {
				return fmt.Errorf("arch replay: %w", err)
			}
			v.TraceHashes[name] = fmt.Sprintf("%x", sha256.Sum256(b))
			t, err := conformance.ReadITF(p)
			if err != nil {
				v.Findings = append(v.Findings, report.Finding{Category: report.CategoryTool, Trace: name, Message: err.Error()})
				continue
			}
			n, f := replayModel(ev.model, name, t, v.Coverage)
			v.Traces++
			v.Transitions += n
			if f != nil {
				v.Findings = append(v.Findings, *f)
			}
		}
	}
	switch {
	case len(findings) > 0:
	case hasAdapter:
		findings, summary := replayImplementation(g, ev, paths)
		v.Findings = append(v.Findings, findings...)
		v.Replay = summary
	default:
		v.Findings = append(v.Findings, report.Finding{Category: report.CategoryUnsupported, Message: fmt.Sprintf(noAdapter, filepath.Join(g.out, adapterDir))})
	}
	return conclude(g, v, filepath.Join(g.out, replayReport), "replay")
}

// replayResult is one line of the generated adapter's output.
type replayResult struct {
	Trace    string         `json:"trace"`
	Steps    int            `json:"steps"`
	Coverage map[string]int `json:"coverage"`
	Category string         `json:"category"`
	Step     int            `json:"step"`
	Event    string         `json:"event"`
	Message  string         `json:"message"`
	Property string         `json:"property"`
	Diverged []string       `json:"diverged"`
	// Pinned, Divergence, Exhausted, Free and Clock describe a contained
	// replay (ADR-0016).
	Pinned     bool     `json:"pinned"`
	Divergence int      `json:"divergence"`
	Exhausted  int      `json:"exhausted"`
	Free       []string `json:"free"`
	Clock      string   `json:"clock"`
	// Unobserved lists the external effects the adapter cannot gate.
	Unobserved []string `json:"unobserved"`
}

// replayImplementation builds the generated adapter in the project's
// module and runs it over the traces. Each failed trace is a finding of
// the adapter's category; a build or run failure is a tool finding. The
// summary counts how the controller followed the traces (ADR-0016).
func replayImplementation(g globals, ev evidence, paths []string) ([]report.Finding, *report.Replay) {
	results, err := runAdapter(g, ev, paths, nil)
	if err != nil {
		return []report.Finding{{Category: report.CategoryTool, Message: "replay adapter: " + err.Error()}}, nil
	}
	var findings []report.Finding
	summary := &report.Replay{}
	free := map[string]bool{}
	unobserved := map[string]bool{}
	for _, r := range results {
		if r.Category != "" {
			findings = append(findings, report.Finding{Category: r.Category, Trace: r.Trace, Step: r.Step, Event: r.Event, Property: r.Property, Message: "implementation: " + r.Message})
			continue
		}
		if r.Pinned {
			summary.Pinned++
		} else {
			summary.Contained++
		}
		if r.Exhausted > 0 {
			summary.Exhausted++
		}
		for _, e := range r.Unobserved {
			unobserved[e] = true
		}
		for _, l := range r.Free {
			free[l] = true
		}
		summary.Clock = r.Clock
	}
	for l := range free {
		summary.Free = append(summary.Free, l)
	}
	sort.Strings(summary.Free)
	for e := range unobserved {
		summary.Unobserved = append(summary.Unobserved, e)
	}
	sort.Strings(summary.Unobserved)
	if len(summary.Unobserved) > 0 {
		// The outcomes of these effects are free: the implementation
		// performed them where the adapter could not see them.
		findings = append(findings, report.Finding{Category: report.CategoryUnsupported, Message: fmt.Sprintf("external effects %s are not gated: no field of the reconciler holds their interface or a function returning it, so the implementation performs them unobserved and their outcomes are free (ADR-0016)", strings.Join(summary.Unobserved, ", "))})
	}
	return findings, summary
}

// runAdapter builds the generated adapter and runs it over the traces. In
// the adopter's own module the adapter builds through a build overlay, so
// the module's tree stays untouched; the module must require this
// library. A pinned module is read-only and requires nothing of this
// library, so the adapter builds in a scratch module that requires both,
// at the library version arch was built from (libraryRequirement). The
// files under adapter/overlay join the project's packages by their path
// under the module root in both cases, through the overlay. extra adds
// files to the overlay, keyed by the absolute path they replace: a mutated
// source file builds the adapter against the mutant. It returns one result
// per trace.
func runAdapter(g globals, ev evidence, paths []string, extra map[string]string) ([]replayResult, error) {
	dir := filepath.Join(g.out, adapterDir)
	entries, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(ev.project.Root)
	if err != nil {
		return nil, err
	}
	outAbs, err := filepath.Abs(g.out)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "arch-replay-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	replace := map[string]string{}
	overlayDir := filepath.Join(dir, adapterOverlayDir)
	if err := filepath.WalkDir(overlayDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ".go" {
			return nil
		}
		rel, err := filepath.Rel(overlayDir, p)
		if err != nil {
			return err
		}
		replace[filepath.Join(root, rel)] = p
		return nil
	}); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for original, mutant := range extra {
		replace[original] = mutant
	}
	var pkg string
	cmdDir := root
	if ev.project.Pinned() {
		// Files beneath the module cache cannot be overlaid, so the inject
		// files of the gates go into a writable copy of the pinned module
		// that the scratch module replaces the requirement with.
		moduleDir := ""
		if len(replace) > 0 {
			moduleDir = filepath.Join(tmp, scratchModuleDir)
			if err := copyModuleTree(root, moduleDir); err != nil {
				return nil, fmt.Errorf("copy of the pinned module: %w", err)
			}
			for original, file := range replace {
				rel, err := filepath.Rel(root, original)
				if err != nil || strings.HasPrefix(rel, "..") {
					return nil, fmt.Errorf("overlay file %s is outside the pinned module %s", original, root)
				}
				if err := copyFile(file, filepath.Join(moduleDir, rel)); err != nil {
					return nil, err
				}
			}
			replace = map[string]string{}
		}
		mainDir := filepath.Join(tmp, "adapter")
		if err := os.MkdirAll(mainDir, 0o755); err != nil {
			return nil, err
		}
		for _, e := range entries {
			b, err := os.ReadFile(e)
			if err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(mainDir, filepath.Base(e)), b, 0o644); err != nil {
				return nil, err
			}
		}
		if err := writeScratchModule(tmp, ev.project.Spec.Module, ev.project.Spec.Version, moduleDir != ""); err != nil {
			return nil, err
		}
		pkg, cmdDir = "./adapter", tmp
	} else {
		virtual := filepath.Join("internal", fmt.Sprintf("archreplay_%x", sha256.Sum256([]byte(outAbs)))[:16])
		for _, e := range entries {
			replace[filepath.Join(root, virtual, filepath.Base(e))] = e
		}
		pkg = "./" + filepath.ToSlash(virtual)
	}
	overlay, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return nil, err
	}
	overlayPath := filepath.Join(tmp, "overlay.json")
	if err := os.WriteFile(overlayPath, overlay, 0o600); err != nil {
		return nil, err
	}
	args := []string{"run", "-overlay", overlayPath, pkg, "-model", filepath.Join(outAbs, specFile)}
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		args = append(args, abs)
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = cmdDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go run in %s: %w\n%s", cmdDir, err, strings.TrimSpace(stderr.String()))
	}
	var results []replayResult
	dec := json.NewDecoder(&stdout)
	for {
		var r replayResult
		if err := dec.Decode(&r); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("adapter output: %w", err)
		}
		results = append(results, r)
	}
	return results, nil
}

// libraryEnv names the checkout of this library a scratch module replaces
// the requirement with when arch is built from source.
const libraryEnv = "ARCH_LIBRARY"

// libraryRequirement returns the go.mod lines that require this library in
// a scratch module: at the version arch was built from, or, when arch is
// built from source, at a placeholder version replaced with the checkout
// ARCH_LIBRARY names.
func libraryRequirement() (string, error) {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Path == "" {
		return "", fmt.Errorf("arch carries no build information, so the library it was built from is unknown")
	}
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return fmt.Sprintf("require %s %s\n", info.Main.Path, v), nil
	}
	checkout := os.Getenv(libraryEnv)
	if checkout == "" {
		return "", fmt.Errorf("arch is built from source, so the adapter of a pinned module needs the library's checkout: set %s to it", libraryEnv)
	}
	abs, err := filepath.Abs(checkout)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(abs, "go.mod")); err != nil {
		return "", fmt.Errorf("%s: %s is not a module checkout: %w", libraryEnv, abs, err)
	}
	return fmt.Sprintf("require %s v0.0.0\nreplace %s => %s\n", info.Main.Path, info.Main.Path, abs), nil
}

// writeScratchModule writes the go.mod of a scratch module in dir that
// requires the pinned project module and this library, and tidies it. The
// combined module graph may need modules the cache lacks, so the tidy
// fetches through the proxy arch was run with, not offline.
func writeScratchModule(dir, module, version string, local bool) error {
	library, err := libraryRequirement()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(scratchModule(module, version, library, local)), 0o644); err != nil {
		return err
	}
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = dir
	tidy.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "GOPROXY="+moduleProxy)
	var stderr bytes.Buffer
	tidy.Stderr = &stderr
	if err := tidy.Run(); err != nil {
		return fmt.Errorf("go mod tidy of the scratch module in %s: %w\n%s", dir, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// scratchModuleDir is the directory of the scratch module that holds the
// writable copy of the pinned module.
const scratchModuleDir = "module"

// copyModuleTree copies the regular files under src to dst, keeping the layout.
func copyModuleTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFile(p, filepath.Join(dst, rel))
	})
}

// copyFile copies one file, creating the directories of dst.
func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

// scratchModule is the go.mod of a scratch module that requires the pinned
// project module at its version and this library as library says, at the
// Go version arch runs on. With local set, a writable copy of the module
// under scratchModuleDir replaces the requirement.
func scratchModule(module, version, library string, local bool) string {
	goVersion := strings.TrimPrefix(runtime.Version(), "go")
	if i := strings.IndexAny(goVersion, "- "); i > 0 {
		goVersion = goVersion[:i]
	}
	mod := fmt.Sprintf("module archreplay\n\ngo %s\n\nrequire %s %s\n%s", goVersion, module, version, library)
	if local {
		mod += fmt.Sprintf("replace %s => ./%s\n", module, scratchModuleDir)
	}
	return mod
}
