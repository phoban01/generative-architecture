package adaptergen

import (
	"fmt"

	"github.com/phoban01/generative-architecture/pkg/ir"
)

// kindConstants names the ir constant for each node kind in generated code.
var kindConstants = map[string]string{
	ir.NodeBranch: "ir.NodeBranch",
	ir.NodeEffect: "ir.NodeEffect",
	ir.NodeAssign: "ir.NodeAssign",
	ir.NodeReturn: "ir.NodeReturn",
}

type gatedNode struct {
	ID     string
	Kind   string
	Const  string
	Effect string
}

func gatedNodes(p ir.Process) ([]gatedNode, error) {
	if p.ID == "" {
		return nil, fmt.Errorf("process has no id")
	}
	if len(p.Nodes) == 0 {
		return nil, fmt.Errorf("process %s has no nodes", p.ID)
	}
	ids := map[string]bool{}
	for _, n := range p.Nodes {
		if n.ID == "" {
			return nil, fmt.Errorf("process %s: node has no id", p.ID)
		}
		if ids[n.ID] {
			return nil, fmt.Errorf("process %s: duplicate node %s", p.ID, n.ID)
		}
		ids[n.ID] = true
	}
	if p.Entry != "" && !ids[p.Entry] {
		return nil, fmt.Errorf("process %s: entry %s is not a node", p.ID, p.Entry)
	}
	nodes := make([]gatedNode, 0, len(p.Nodes))
	for _, n := range p.Nodes {
		c, ok := kindConstants[n.Kind]
		if !ok {
			return nil, fmt.Errorf("process %s: node %s has unknown kind %q; expected branch, effect, assign or return", p.ID, n.ID, n.Kind)
		}
		if n.Kind == ir.NodeEffect && n.Effect == "" {
			return nil, fmt.Errorf("process %s: effect node %s names no effect", p.ID, n.ID)
		}
		if n.Kind != ir.NodeEffect && n.Effect != "" {
			return nil, fmt.Errorf("process %s: %s node %s names effect %s", p.ID, n.Kind, n.ID, n.Effect)
		}
		for _, next := range []string{n.Next, n.Else} {
			if next != "" && !ids[next] {
				return nil, fmt.Errorf("process %s: node %s continues to unknown node %s", p.ID, n.ID, next)
			}
		}
		nodes = append(nodes, gatedNode{ID: n.ID, Kind: n.Kind, Const: c, Effect: n.Effect})
	}
	return nodes, nil
}

// GenerateGating emits a file of package pkg defining
//
//	func ApplyProcessEvent(ctx context.Context, gate *effect.Gate, nodes map[string]ir.Node, event string, observe func(id string, r effect.Result)) error
//
// for the process p. The event is a node ID. An effect node waits on the
// gate for the controller's next boundary, requires its descriptor to be the
// node's effect, completes the call and reports the result to observe.
// Branch and assign nodes are no-ops; return nodes are left to the caller.
// The nodes map is the loaded process: each case checks the node it was
// generated for still has that kind and effect, so stale generated code
// fails instead of gating the wrong boundary.
func GenerateGating(pkg string, p ir.Process) ([]byte, error) {
	if err := validPackage(pkg); err != nil {
		return nil, err
	}
	nodes, err := gatedNodes(p)
	if err != nil {
		return nil, err
	}
	return render("gating", gatingTemplate, struct {
		Header  string
		Package string
		ID      string
		Nodes   []gatedNode
	}{Header, pkg, p.ID, nodes})
}

const gatingTemplate = `{{.Header}}

package {{.Package}}

import (
	"context"
	"fmt"

	"github.com/phoban01/generative-architecture/pkg/effect"
	"github.com/phoban01/generative-architecture/pkg/ir"
)

// ApplyProcessEvent gates the node of process {{.ID}} named event at its
// effect boundary. An effect node waits for the controller to reach the gate,
// checks it reached the node's effect, completes the call and passes the
// result to observe. Branch and assign nodes make no API call and are no-ops;
// return nodes are left to the caller, which owns the invocation. The loaded
// nodes must agree with the process this file was generated from.
func ApplyProcessEvent(ctx context.Context, gate *effect.Gate, nodes map[string]ir.Node, event string, observe func(id string, r effect.Result)) error {
	node, ok := nodes[event]
	if !ok {
		return fmt.Errorf("unknown process event %q", event)
	}
	switch event {
{{- range .Nodes}}
	case {{q .ID}}:
{{- if eq .Kind "effect"}}
		if err := gatingExpect(event, node, ir.NodeEffect, {{q .Effect}}); err != nil {
			return err
		}
		return gatingBoundary(ctx, gate, event, {{q .Effect}}, observe)
{{- else}}
		return gatingExpect(event, node, {{.Const}}, "")
{{- end}}
{{- end}}
	}
	return fmt.Errorf("process event %q is not a node of process %s", event, {{q .ID}})
}

// gatingExpect checks that a loaded node still has the kind and effect this
// file was generated for.
func gatingExpect(id string, node ir.Node, kind, effectID string) error {
	if node.Kind != kind || node.Effect != effectID {
		return fmt.Errorf("node %s: generated for %s %q, loaded as %s %q", id, kind, effectID, node.Kind, node.Effect)
	}
	return nil
}

// gatingBoundary waits for the controller's next effect boundary, requires it
// to be effectID, completes it without injecting an error and reports the
// result. A mismatched boundary is left pending for the caller to release by
// cancelling the invocation context.
func gatingBoundary(ctx context.Context, gate *effect.Gate, id, effectID string, observe func(string, effect.Result)) error {
	boundary, err := gate.Next(ctx)
	if err != nil {
		return err
	}
	if boundary.Call.Descriptor.ID != effectID {
		return fmt.Errorf("node %s: expected effect %s, got %s", id, effectID, boundary.Call.Descriptor.ID)
	}
	result, err := boundary.Complete(ctx, nil)
	if err != nil {
		return err
	}
	if observe != nil {
		observe(id, result)
	}
	return result.Err
}
`

// BoundaryEvent names one outcome of an effect of a process: replaying the
// event completes the controller's pending boundary for Effect and requires
// the call to classify as Outcome. Class is the outcome's error class from
// the effect's summary: empty for success, notFound, alreadyExists,
// conflict or transient. A transient outcome injects the error instead of
// executing the call; every other class comes from the API's own answer.
type BoundaryEvent struct {
	Name    string
	Effect  string
	Outcome string
	Class   string
	// Silent marks a success outcome the implementation reaches without a
	// call, so no result classifies as it (ADR-0017).
	Silent bool
}

// Error classes of an outcome, as the summaries name them.
const (
	classNotFound      = "notFound"
	classAlreadyExists = "alreadyExists"
	classConflict      = "conflict"
	classTransient     = "transient"
)

// classChecks maps each error class to the apimachinery predicate that
// recognizes it in a completed call's error.
var classChecks = map[string]string{
	classNotFound:      "apierrors.IsNotFound(err)",
	classAlreadyExists: "apierrors.IsAlreadyExists(err)",
	classConflict:      "apierrors.IsConflict(err)",
}

type boundaryCase struct {
	Name    string
	Effect  string
	Outcome string
	Inject  bool
	Silent  bool
}

// boundaryEffect is one effect of the process with its outcomes by class:
// the success outcome, the classified error outcomes and the transient one
// a completed call falls back to.
type boundaryEffect struct {
	ID        string
	Success   string
	Classes   []struct{ Check, Outcome string }
	Transient string
	Pinned    bool
	Namespace string
	Object    string
}

// processEffects lists the effects of p in the order their first node
// appears, checking every effect node is reachable from the entry. An
// effect may be performed by several nodes.
func processEffects(p ir.Process) ([]string, error) {
	nodes := map[string]ir.Node{}
	for _, n := range p.Nodes {
		nodes[n.ID] = n
	}
	entry := p.Entry
	if entry == "" {
		entry = p.Nodes[0].ID
	}
	reached := map[string]bool{entry: true}
	queue := []string{entry}
	for len(queue) > 0 {
		n := nodes[queue[0]]
		queue = queue[1:]
		for _, next := range []string{n.Next, n.Else} {
			if next != "" && !reached[next] {
				reached[next] = true
				queue = append(queue, next)
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, n := range p.Nodes {
		if n.Kind != ir.NodeEffect {
			continue
		}
		if !reached[n.ID] {
			return nil, fmt.Errorf("process %s: effect node %s is unreachable from the entry", p.ID, n.ID)
		}
		if !seen[n.Effect] {
			seen[n.Effect] = true
			out = append(out, n.Effect)
		}
	}
	return out, nil
}

func boundaryCases(p ir.Process, events []BoundaryEvent, targets map[string]ir.ObjectRef) ([]boundaryCase, []boundaryEffect, error) {
	if _, err := gatedNodes(p); err != nil {
		return nil, nil, err
	}
	ids, err := processEffects(p)
	if err != nil {
		return nil, nil, err
	}
	if len(events) == 0 {
		return nil, nil, fmt.Errorf("process %s: at least one boundary event is required", p.ID)
	}
	effects := map[string]*boundaryEffect{}
	var ordered []*boundaryEffect
	for _, id := range ids {
		e := &boundaryEffect{ID: id}
		if key, ok := targets[id]; ok {
			if key.Name == "" || key.Cluster != "" {
				return nil, nil, fmt.Errorf("process %s: target of %s must name one object of the implicit cluster", p.ID, id)
			}
			e.Pinned, e.Namespace, e.Object = true, key.Namespace, key.Name
		}
		effects[id] = e
		ordered = append(ordered, e)
	}
	for id := range targets {
		if _, ok := effects[id]; !ok {
			return nil, nil, fmt.Errorf("process %s: target given for %s, which is not an effect of the process", p.ID, id)
		}
	}
	names := map[string]bool{}
	outcomes := map[string]bool{}
	cases := make([]boundaryCase, 0, len(events))
	for _, ev := range events {
		if ev.Name == "" {
			return nil, nil, fmt.Errorf("process %s: boundary event of %s has no name", p.ID, ev.Effect)
		}
		if names[ev.Name] {
			return nil, nil, fmt.Errorf("process %s: boundary event %s declared twice", p.ID, ev.Name)
		}
		names[ev.Name] = true
		e, ok := effects[ev.Effect]
		if !ok {
			return nil, nil, fmt.Errorf("process %s: boundary event %s names %q, which is not an effect of the process", p.ID, ev.Name, ev.Effect)
		}
		if ev.Outcome == "" {
			return nil, nil, fmt.Errorf("process %s: boundary event %s names no outcome", p.ID, ev.Name)
		}
		// Several events may name one outcome, as the actions of an effect
		// performed at several nodes do; one outcome per class suffices.
		if !outcomes[ev.Effect+"/"+ev.Outcome] {
			outcomes[ev.Effect+"/"+ev.Outcome] = true
			switch {
			case ev.Silent:
				if ev.Class != "" {
					return nil, nil, fmt.Errorf("process %s: boundary event %s is silent and has error class %q", p.ID, ev.Name, ev.Class)
				}
			case ev.Class == "":
				if e.Success != "" && e.Success != ev.Outcome {
					return nil, nil, fmt.Errorf("process %s: effect %s has two success outcomes, %s and %s", p.ID, ev.Effect, e.Success, ev.Outcome)
				}
				e.Success = ev.Outcome
			case ev.Class == classTransient:
				if e.Transient != "" && e.Transient != ev.Outcome {
					return nil, nil, fmt.Errorf("process %s: effect %s has two transient outcomes, %s and %s", p.ID, ev.Effect, e.Transient, ev.Outcome)
				}
				e.Transient = ev.Outcome
			default:
				check, ok := classChecks[ev.Class]
				if !ok {
					return nil, nil, fmt.Errorf("process %s: boundary event %s has error class %q; expected notFound, alreadyExists, conflict or transient", p.ID, ev.Name, ev.Class)
				}
				e.Classes = append(e.Classes, struct{ Check, Outcome string }{check, ev.Outcome})
			}
		}
		cases = append(cases, boundaryCase{Name: ev.Name, Effect: ev.Effect, Outcome: ev.Outcome, Inject: ev.Class == classTransient, Silent: ev.Silent})
	}
	var out []boundaryEffect
	for _, e := range ordered {
		if e.Success == "" {
			return nil, nil, fmt.Errorf("process %s: no boundary event completes %s successfully", p.ID, e.ID)
		}
		out = append(out, *e)
	}
	return cases, out, nil
}

// GenerateBoundaryGating emits a file of package pkg defining
//
//	func ApplyBoundary(ctx context.Context, gate *effect.Gate, event string) (Boundary, bool, error)
//	func BoundaryOutcomes() map[string]BoundaryOutcome
//	func CheckBoundary(b *effect.Boundary) error
//	func CompleteBoundary(ctx context.Context, b *effect.Boundary, inject bool) (Boundary, error)
//
// for the process p. ApplyBoundary replays one event: it completes the
// controller's next effect boundary, which must be the event's effect and,
// when targets names an object for that effect, address that object, and
// requires the call to classify as the event's outcome; a transient
// outcome injects the error instead of executing the call. The bool
// reports whether event named a boundary, so callers can route other
// events elsewhere. The other three serve a contained replay (ADR-0016),
// which takes boundaries from the gate as the controller reaches them:
// CheckBoundary requires a boundary to be a known effect on its declared
// object, CompleteBoundary completes it and names the outcome the result
// classifies as, and BoundaryOutcomes lists the events by name. Every
// effect of p needs a success event; error events are optional.
func GenerateBoundaryGating(pkg string, p ir.Process, events []BoundaryEvent, targets map[string]ir.ObjectRef) ([]byte, error) {
	if err := validPackage(pkg); err != nil {
		return nil, err
	}
	cases, effects, err := boundaryCases(p, events, targets)
	if err != nil {
		return nil, err
	}
	return render("boundary gating", boundaryGatingTemplate, struct {
		Header  string
		Package string
		ID      string
		Cases   []boundaryCase
		Effects []boundaryEffect
	}{Header, pkg, p.ID, cases, effects})
}

const boundaryGatingTemplate = `{{.Header}}

package {{.Package}}

import (
	"context"
	"errors"
	"fmt"

	"github.com/phoban01/generative-architecture/pkg/effect"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// Boundary is one completed effect boundary of process {{.ID}}.
type Boundary struct {
	// Effect is the effect the controller reached; Outcome the outcome
	// its result classifies as.
	Effect  string
	Outcome string
	// Result is the completed call; Result.Err is set exactly when the
	// call failed or an error was injected.
	Result effect.Result
}

// BoundaryOutcome is one outcome of an effect of process {{.ID}} by the
// event that names it. Inject is set for a transient outcome, which the
// replay injects instead of executing the call. Silent is set for an
// outcome the implementation reaches without a call (ADR-0017).
type BoundaryOutcome struct {
	Event   string
	Effect  string
	Outcome string
	Inject  bool
	Silent  bool
}

// boundaryOutcomes lists the boundary events of process {{.ID}}.
var boundaryOutcomes = map[string]BoundaryOutcome{
{{- range .Cases}}
	{{q .Name}}: {Event: {{q .Name}}, Effect: {{q .Effect}}, Outcome: {{q .Outcome}}, Inject: {{.Inject}}{{if .Silent}}, Silent: true{{end}}},
{{- end}}
}

// BoundaryOutcomes returns the boundary events of process {{.ID}} by name.
func BoundaryOutcomes() map[string]BoundaryOutcome {
	out := make(map[string]BoundaryOutcome, len(boundaryOutcomes))
	for name, o := range boundaryOutcomes {
		out[name] = o
	}
	return out
}

// ApplyBoundary completes the effect boundary of process {{.ID}} that event
// names. It returns false when event names no boundary.
func ApplyBoundary(ctx context.Context, gate *effect.Gate, event string) (Boundary, bool, error) {
	o, ok := boundaryOutcomes[event]
	if !ok {
		return Boundary{}, false, nil
	}
	b, err := gate.Next(ctx)
	if err != nil {
		return Boundary{}, true, err
	}
	if b.Call.Descriptor.ID != o.Effect {
		return Boundary{}, true, fmt.Errorf("expected effect %s, got %s", o.Effect, b.Call.Descriptor.ID)
	}
	if err := CheckBoundary(b); err != nil {
		return Boundary{}, true, err
	}
	done, err := CompleteBoundary(ctx, b, o.Inject)
	if err != nil {
		return Boundary{}, true, err
	}
	if done.Outcome != o.Outcome {
		return Boundary{}, true, fmt.Errorf("effect %s: unexpected API outcome %s (%v); the event expects %s", o.Effect, done.Outcome, done.Result.Err, o.Outcome)
	}
	return done, true, nil
}

// gatingInjected is the transient error an error event injects.
var gatingInjected = errors.New("injected transient error")

// boundaryTargets names the object each pinned effect addresses.
var boundaryTargets = map[string]effect.Key{
{{- range .Effects}}{{if .Pinned}}
	{{q .ID}}: {Namespace: {{q .Namespace}}, Name: {{q .Object}}},
{{- end}}{{end}}
}

// CheckBoundary requires a pending boundary to be an effect of process
// {{.ID}}, or when the call may complete several effects (ADR-0017) every
// candidate to be one, and an effect that addresses one declared object
// to address it. A mismatched boundary is left pending for the caller to
// release by cancelling the invocation context.
func CheckBoundary(b *effect.Boundary) error {
	ids := []string{b.Call.Descriptor.ID}
	for _, d := range b.Call.Candidates {
		ids = append(ids, d.ID)
	}
	for _, id := range ids {
		known := false
		for _, o := range boundaryOutcomes {
			if o.Effect == id {
				known = true
				break
			}
		}
		if !known {
			return fmt.Errorf("effect %s is not an effect of process {{.ID}}", id)
		}
		if key, pinned := boundaryTargets[id]; pinned && b.Call.Key != key {
			return fmt.Errorf("effect %s: unexpected object key %+v", id, b.Call.Key)
		}
	}
	return nil
}

// CompleteBoundary completes a pending boundary, injecting a transient
// error instead of executing the call when inject is set, and names the
// outcome the result classifies as.
func CompleteBoundary(ctx context.Context, b *effect.Boundary, inject bool) (Boundary, error) {
	var injected error
	if inject {
		injected = gatingInjected
	}
	result, err := b.Complete(ctx, injected)
	if err != nil {
		return Boundary{}, err
	}
	id := b.Call.Descriptor.ID
	return Boundary{Effect: id, Outcome: boundaryOutcome(id, result.Err), Result: result}, nil
}

// ClassifyBoundary names the outcome of effect effectID that err, the
// error of its completed call or of a helper invocation (ADR-0017),
// classifies as.
func ClassifyBoundary(effectID string, err error) string { return boundaryOutcome(effectID, err) }

// boundaryOutcome classifies the error of a completed call of an effect by
// the outcomes of the effect's summary: the success outcome for no error,
// a classified outcome for the API errors the summary names, and the
// transient outcome for every other error.
func boundaryOutcome(effectID string, err error) string {
	switch effectID {
{{- range .Effects}}
	case {{q .ID}}:
		switch {
		case err == nil:
			return {{q .Success}}
{{- range .Classes}}
		case {{.Check}}:
			return {{q .Outcome}}
{{- end}}
		}
		return {{q .Transient}}
{{- end}}
	}
	return ""
}
`
