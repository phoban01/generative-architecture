package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"

	"github.com/phoban01/generative-architecture/pkg/boundary"
	"github.com/phoban01/generative-architecture/pkg/composition"
	"github.com/phoban01/generative-architecture/pkg/conformance"
	"github.com/phoban01/generative-architecture/pkg/ir"
	"github.com/phoban01/generative-architecture/pkg/krm"
	"github.com/phoban01/generative-architecture/pkg/model"
	"github.com/phoban01/generative-architecture/pkg/project"
	"github.com/phoban01/generative-architecture/pkg/receipt"
	"github.com/phoban01/generative-architecture/pkg/report"
)

// Files arch check and arch replay read and write under --out.
const (
	tracesDir    = "traces"
	checkReport  = "report.yaml"
	replayReport = "replay.yaml"
)

// evidence is a generated model with the receipt of its inputs.
type evidence struct {
	project  project.Project
	spec     model.Spec
	model    *model.Compiled
	modelSHA string
	receipt  generationReceipt
	// links are the resource bindings of a composed model, from the
	// composition document arch generate writes; empty for one controller.
	links []composition.Link
	// assumptions are the boundary assumptions the project document names;
	// the report lists them because no run checks them.
	assumptions []report.AssumptionResult
	// warnings lists the library inputs that drifted (ADR-0009).
	warnings []string
}

// loadEvidence reads what arch generate wrote and compares the receipt
// with the current inputs. Each drifted owned input is a tool finding: the
// model no longer derives from the inputs, so evidence about it is
// invalid. A drifted library input is a warning on stderr and in the
// report. It does not block the run (ADR-0009).
func loadEvidence(g globals) (evidence, []report.Finding, error) {
	var ev evidence
	p, err := loadProject(g)
	if err != nil {
		return ev, nil, err
	}
	ev.project = p
	irPath := filepath.Join(g.out, irFile)
	doc, err := ir.Read(irPath)
	if errors.Is(err, os.ErrNotExist) {
		return ev, nil, fmt.Errorf("%s not found; run arch extract and arch generate first", irPath)
	}
	if err != nil {
		return ev, nil, err
	}
	if err := checkSupport(g, p, doc); err != nil {
		return ev, nil, err
	}
	specPath := filepath.Join(g.out, specFile)
	if _, err := os.Stat(specPath); errors.Is(err, os.ErrNotExist) {
		return ev, nil, fmt.Errorf("%s not found; run arch generate first", specPath)
	}
	if _, err := krm.Read(specPath, "TransitionModel", &ev.spec); err != nil {
		return ev, nil, err
	}
	if ev.model, err = model.Compile(ev.spec); err != nil {
		return ev, nil, fmt.Errorf("%s: %w", specPath, err)
	}
	ev.modelSHA = fmt.Sprintf("%x", sha256.Sum256([]byte(ev.model.Quint())))
	var composed compositionDoc
	if err := krm.ReadResult(filepath.Join(g.out, compositionFile), compositionKind, &composed); err == nil {
		ev.links = composed.Links
	} else if !errors.Is(err, os.ErrNotExist) {
		return ev, nil, err
	}
	if ev.assumptions, err = boundaryAssumptions(p); err != nil {
		return ev, nil, err
	}
	if ev.receipt, err = readReceipt(filepath.Join(g.out, receiptsFile)); err != nil {
		return ev, nil, err
	}
	// A pinned module's receipt lists the project documents, relative to
	// the document directory (ADR-0014).
	ev.receipt.Root = p.Root
	if ev.receipt.Pinned() {
		ev.receipt.Root = p.Dir
	}
	drift, err := receipt.Verify(ev.receipt.Receipt)
	if err != nil {
		return ev, nil, err
	}
	owned, library := receipt.Split(drift)
	var findings []report.Finding
	for _, d := range owned {
		findings = append(findings, report.Finding{Category: report.CategoryTool, Message: fmt.Sprintf("input %s since arch generate; run arch generate again", d)})
	}
	for _, d := range library {
		w := fmt.Sprintf("library input %s since arch generate", d)
		ev.warnings = append(ev.warnings, w)
		fmt.Fprintf(g.stderr, "warning: %s; run arch generate again before a release\n", w)
	}
	for _, f := range ev.receipt.Generated {
		b, err := os.ReadFile(filepath.Join(g.out, f.Path))
		if err != nil {
			findings = append(findings, report.Finding{Category: report.CategoryTool, Message: fmt.Sprintf("generated input %s: %v", f.Path, err)})
		} else if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != f.SHA256 {
			findings = append(findings, report.Finding{Category: report.CategoryTool, Message: fmt.Sprintf("generated input %s changed since arch generate; run arch generate again", f.Path)})
		}
	}
	return ev, findings, nil
}

// verification starts a report on the evidence. tools adds the exact
// versions of the tools the run used to the receipt's.
func (ev evidence) verification(scope string, tools map[string]string) report.Verification {
	r := ev.receipt.Receipt
	r.Tools = map[string]string{}
	for name, version := range ev.receipt.Tools {
		r.Tools[name] = version
	}
	for name, version := range tools {
		r.Tools[name] = version
	}
	return report.Verification{Name: ev.project.Name, Scope: scope, Model: modelFile, ModelSHA256: ev.modelSHA, Coverage: map[string]int{}, TraceHashes: map[string]string{}, Receipt: r, Generated: ev.receipt.Generated, Warnings: ev.warnings, Assumptions: ev.assumptions}
}

// replayModel replays one trace through the original CEL of m. A state
// that is not the CEL successor of its predecessor is a conformance
// finding; a state that violates a property is a safety finding. It
// returns the transitions it evaluated and stops at the first finding.
func replayModel(m *model.Compiled, name string, t conformance.Trace, coverage map[string]int) (int, *report.Finding) {
	finding := func(category string, step int, event string, err error) *report.Finding {
		return &report.Finding{Category: category, Trace: name, Step: step, Event: event, Message: err.Error()}
	}
	if len(t.States) == 0 || t.States[0].Event != "init" {
		return 0, finding(report.CategoryConformance, 0, "", fmt.Errorf("trace does not begin at init"))
	}
	state, err := m.Initial()
	if err != nil {
		return 0, finding(report.CategoryTool, 0, "init", err)
	}
	transitions := 0
	for i, s := range t.States {
		if i > 0 {
			if state, err = m.Next(state, s.Event); err != nil {
				return transitions, finding(report.CategoryConformance, i, s.Event, fmt.Errorf("the model does not allow %s here: %w", s.Event, err))
			}
			transitions++
			coverage[s.Event]++
		}
		if diff := differing(state, s.Values); len(diff) > 0 {
			return transitions, finding(report.CategoryConformance, i, s.Event, fmt.Errorf("trace and model disagree on %v", diff))
		}
		if err := m.Check(state, s.Event); err != nil {
			f := finding(report.CategorySafety, i, s.Event, err)
			f.Property = violatedProperty(err)
			return transitions, f
		}
	}
	return transitions, nil
}

// differing lists, sorted, the variables whose values differ.
func differing(want, got map[string]any) []string {
	var out []string
	for name, v := range want {
		if g, ok := got[name]; !ok || !reflect.DeepEqual(g, v) {
			out = append(out, name)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// conclude writes the report and turns its result into the exit status:
// a failure is an error; an incomplete result is an error in verification
// mode and a note on stderr in inventory mode.
func conclude(g globals, v report.Verification, path, command string) error {
	v.Mode = report.ModeOf(g.strict)
	v.Conclude()
	if err := v.Write(path); err != nil {
		return err
	}
	if blocking := v.Blocking(); len(blocking) > 0 {
		f := blocking[0]
		if f.Category == report.CategoryUnsupported {
			return fmt.Errorf("arch %s: %w: %s (see %s)", command, errStrict, f.Message, path)
		}
		return fmt.Errorf("arch %s: %s finding: %s (see %s)", command, f.Category, f.Message, path)
	}
	if n := v.Failures[report.CategoryUnsupported]; n > 0 {
		fmt.Fprintf(g.stderr, "inventory mode: %d unsupported findings in %s; --strict fails on them\n", n, path)
	}
	summary(g.stdout, command, v)
	return nil
}

func summary(w io.Writer, command string, v report.Verification) {
	fmt.Fprintf(w, "%s %s (%s mode): %d traces, %d transitions, %d findings", command, v.Result, v.Mode, v.Traces, v.Transitions, len(v.Findings))
	for _, c := range report.Categories {
		if n := v.Failures[c]; n > 0 {
			fmt.Fprintf(w, ", %d %s", n, c)
		}
	}
	fmt.Fprintln(w)
	v.WriteSections(w)
}

// violatedProperty returns the property a model check error names, or ""
// when the error is not a property violation.
func violatedProperty(err error) string {
	var v *model.PropertyViolation
	if errors.As(err, &v) {
		return v.Property
	}
	return ""
}

// boundaryAssumptions lists the assumptions of every boundary the project
// document names, in document order, under the boundary's component name.
func boundaryAssumptions(p project.Project) ([]report.AssumptionResult, error) {
	var out []report.AssumptionResult
	for _, decl := range p.Spec.Boundaries {
		b, err := boundary.Load(filepath.Join(p.Dir, decl.Path))
		if err != nil {
			return nil, err
		}
		for _, a := range b.Spec.Assumptions {
			out = append(out, report.AssumptionResult{Component: decl.ComponentName(), ID: a.ID, Statement: a.Statement, Evidence: string(a.Evidence), Conformance: a.Conformance.Kind, Reference: a.Conformance.Reference})
		}
	}
	return out, nil
}
