package conformance_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/conformance"
	"github.com/phoban01/generative-architecture/pkg/effect"
	"github.com/phoban01/generative-architecture/pkg/expr"
	"github.com/phoban01/generative-architecture/pkg/model"
)

// choiceModel is a controller whose one branch reads the choice local c:
// true writes, false reads. bump and done are environment events.
func choiceModel(t *testing.T, bound string) *model.Compiled {
	t.Helper()
	u := func(kv ...string) map[string]expr.Expression {
		out := map[string]expr.Expression{}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i]] = expr.Expression(kv[i+1])
		}
		return out
	}
	m, err := model.Compile(model.Spec{Name: "Choice", State: map[string]model.Variable{
		"pc": {Type: "int", Initial: "-1"}, "finished": {Type: "bool", Initial: "false"}, "outcome": {Type: "string", Initial: `""`},
		"c": {Type: "bool", Initial: "false"}, "x": {Type: "int", Initial: "0"}, "processing": {Type: "bool", Initial: "false"},
	}, Actions: []model.Action{
		{Name: "begin", Guard: "!processing", Updates: u("processing", "true", "pc", "1", "finished", "false", "c", "false")},
		{Name: "choose_c_0", Guard: "c != false", Updates: u("c", "false")},
		{Name: "choose_c_1", Guard: "c != true", Updates: u("c", "true")},
		{Name: "node1_branch", Guard: "!finished && pc == 1", Updates: u("pc", "c ? 2 : 3")},
		{Name: "write_ok", Guard: "!finished && pc == 2", Updates: u("x", "x + 1", "pc", "4"), Effect: "write"},
		{Name: "write_error", Guard: "!finished && pc == 2", Updates: u("pc", "5"), Effect: "write"},
		{Name: "read_found", Guard: "!finished && pc == 3", Updates: u("pc", "4"), Effect: "read"},
		{Name: "node4_return", Guard: "!finished && pc == 4", Updates: u("finished", "true", "outcome", `"success"`, "pc", "-1")},
		{Name: "node5_return", Guard: "!finished && pc == 5", Updates: u("finished", "true", "outcome", `"error"`, "pc", "-1")},
		{Name: "finish", Guard: `processing && finished && outcome == "success"`, Updates: u("processing", "false")},
		{Name: "finishError", Guard: `processing && finished && outcome == "error"`, Updates: u("processing", "false")},
		{Name: "bump", Guard: "!processing && x < 2", Updates: u("x", "x + 1")},
		{Name: "done", Guard: "!processing && x == 2", Updates: u()},
	}, Effects: []effect.Descriptor{
		{ID: "write", Resource: effect.Resource{Version: "v1", Kind: "ConfigMap"}, Operation: "update", Consistency: "direct"},
		{ID: "read", Resource: effect.Resource{Version: "v1", Kind: "ConfigMap"}, Operation: "get", Consistency: "direct"},
	}, Properties: []model.Property{{Name: "bounded", Expression: expr.Expression("x <= " + bound)}}})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

var choiceSchedule = conformance.Schedule{Begin: "begin", Finish: []string{"finish", "finishError"}, Effects: map[string]conformance.EffectEvent{
	"write_ok": {Effect: "write", Outcome: "ok"}, "write_error": {Effect: "write", Outcome: "error", Error: true}, "read_found": {Effect: "read", Outcome: "found"},
}}

// scripted is an implementation whose invocations perform the listed
// effects and return the listed result. A write increments x by step.
type scripted struct {
	effects []string
	result  string
	step    int64
	x       int64
	i       int
	running bool
}

type scriptedPending struct {
	s      *scripted
	effect string
}

func (p scriptedPending) Effect() string { return p.effect }
func (p scriptedPending) Complete(_ context.Context, inject bool) (string, error) {
	if inject {
		p.s.result = "finishError"
		return "error", nil
	}
	if p.effect == "write" {
		p.s.x += p.s.step
		return "ok", nil
	}
	return "found", nil
}

func (s *scripted) Apply(_ context.Context, event string) error {
	if event == "bump" {
		s.x++
	}
	return nil
}
func (s *scripted) Project(context.Context) (map[string]any, error) {
	return map[string]any{"x": s.x, "processing": false}, nil
}
func (s *scripted) Begin(context.Context) error { s.i, s.running = 0, true; return nil }
func (s *scripted) Next(context.Context) (conformance.Pending, string, error) {
	if !s.running {
		return nil, "", errors.New("no invocation")
	}
	if s.i < len(s.effects) {
		s.i++
		return scriptedPending{s, s.effects[s.i-1]}, "", nil
	}
	s.running = false
	return nil, s.result, nil
}

func TestReplayContainedPinsThePathTheTraceFixed(t *testing.T) {
	m := choiceModel(t, "5")
	trace, err := conformance.Scenario(m, "begin", "choose_c_1", "node1_branch", "write_ok", "node4_return", "finish", "bump")
	if err != nil {
		t.Fatal(err)
	}
	r, err := conformance.ReplayContained(context.Background(), m, trace, &scripted{effects: []string{"write"}, result: "finish", step: 1}, []string{"x", "processing"}, choiceSchedule)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Pinned || r.Divergence != 0 || r.Exhausted != 0 || len(r.Free) != 0 || r.Steps != 7 {
		t.Fatalf("report %+v", r)
	}
	if r.Coverage["write_ok"] != 1 || r.Coverage["finish"] != 1 || r.Coverage["bump"] != 1 || r.Coverage["begin"] != 1 {
		t.Fatalf("coverage %v", r.Coverage)
	}
}

func TestReplayContainedAdmitsAnotherChoice(t *testing.T) {
	m := choiceModel(t, "5")
	trace, err := conformance.Scenario(m, "begin", "choose_c_1", "node1_branch", "write_ok", "node4_return", "finish", "bump")
	if err != nil {
		t.Fatal(err)
	}
	// The controller reads instead of writing: the model admits it with
	// c false, so the trace's path is not the one taken.
	r, err := conformance.ReplayContained(context.Background(), m, trace, &scripted{effects: []string{"read"}, result: "finish", step: 1}, []string{"x", "processing"}, choiceSchedule)
	if err != nil {
		t.Fatal(err)
	}
	if r.Pinned || r.Divergence != 6 || r.Exhausted != 0 || r.Steps != 7 {
		t.Fatalf("report %+v", r)
	}
	if r.Coverage["read_found"] != 1 || r.Coverage["write_ok"] != 0 {
		t.Fatalf("coverage %v", r.Coverage)
	}
}

func TestReplayContainedInjectsTheTracesErrors(t *testing.T) {
	m := choiceModel(t, "5")
	trace, err := conformance.Scenario(m, "begin", "choose_c_1", "node1_branch", "write_error", "node5_return", "finishError")
	if err != nil {
		t.Fatal(err)
	}
	r, err := conformance.ReplayContained(context.Background(), m, trace, &scripted{effects: []string{"write"}, result: "finish", step: 1}, []string{"x", "processing"}, choiceSchedule)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Pinned || r.Coverage["write_error"] != 1 || r.Coverage["finishError"] != 1 {
		t.Fatalf("report %+v", r)
	}
}

func TestReplayContainedExhaustsTheSchedule(t *testing.T) {
	m := choiceModel(t, "5")
	trace, err := conformance.Scenario(m, "begin", "choose_c_1", "node1_branch", "write_ok", "node4_return", "finish", "bump", "done")
	if err != nil {
		t.Fatal(err)
	}
	// Reading leaves x at 0; after bump x is 1 and done is disabled.
	r, err := conformance.ReplayContained(context.Background(), m, trace, &scripted{effects: []string{"read"}, result: "finish", step: 1}, []string{"x", "processing"}, choiceSchedule)
	if err != nil {
		t.Fatal(err)
	}
	if r.Pinned || r.Exhausted != 8 || r.Steps != 7 {
		t.Fatalf("report %+v", r)
	}
}

func TestReplayContainedFailures(t *testing.T) {
	m := choiceModel(t, "5")
	trace, err := conformance.Scenario(m, "begin", "choose_c_1", "node1_branch", "write_ok", "node4_return", "finish", "bump")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		impl     *scripted
		category conformance.Category
		message  string
	}{
		{"unexplained effect", &scripted{effects: []string{"delete"}, result: "finish", step: 1}, conformance.CategoryConformance, "performs delete; the model admits write, read"},
		{"second effect", &scripted{effects: []string{"write", "read"}, result: "finish", step: 1}, conformance.CategoryConformance, "performs read; the model admits finish"},
		{"result", &scripted{effects: []string{"write"}, result: "finishError", step: 1}, conformance.CategoryConformance, "returned finishError; the model admits finish"},
		{"state", &scripted{effects: []string{"write"}, result: "finish", step: 2}, conformance.CategoryConformance, "no candidate agrees on [x]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := conformance.ReplayContained(context.Background(), m, trace, tc.impl, []string{"x", "processing"}, choiceSchedule)
			f, ok := conformance.AsFailure(err)
			if !ok || f.Category != tc.category || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestReplayContainedReportsSafety(t *testing.T) {
	m := choiceModel(t, "1")
	trace, err := conformance.Scenario(m, "begin", "choose_c_1", "node1_branch", "write_ok", "node4_return", "finish", "bump")
	if err != nil {
		t.Fatal(err)
	}
	_, err = conformance.ReplayContained(context.Background(), m, trace, &scripted{effects: []string{"write"}, result: "finish", step: 1}, []string{"x", "processing"}, choiceSchedule)
	f, ok := conformance.AsFailure(err)
	if !ok || f.Category != conformance.CategorySafety || f.Step != 7 || f.Event != "bump" {
		t.Fatalf("got %v", err)
	}
}

func TestReplayContainedRejectsABadSchedule(t *testing.T) {
	m := choiceModel(t, "5")
	trace, err := conformance.Scenario(m, "begin")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []conformance.Schedule{
		{Begin: "start", Finish: []string{"finish"}},
		{Begin: "begin", Finish: []string{"stop"}},
		{Begin: "begin", Finish: []string{"finish"}, Effects: map[string]conformance.EffectEvent{"write_ok": {Effect: "write"}}},
	} {
		_, err := conformance.ReplayContained(context.Background(), m, trace, &scripted{result: "finish"}, []string{"x"}, s)
		if f, ok := conformance.AsFailure(err); !ok || f.Category != conformance.CategoryTool {
			t.Fatalf("schedule %+v: %v", s, err)
		}
	}
}

// An unobserved effect is one the adapter cannot gate: the implementation
// performs it silently, and the frontier closes under every outcome of
// it, so the replay goes on and the result is still checked.
func TestReplayContainedUnobservedEffect(t *testing.T) {
	m := choiceModel(t, "5")
	trace, err := conformance.Scenario(m, "begin", "node1_branch", "read_found", "node4_return", "finish", "bump")
	if err != nil {
		t.Fatal(err)
	}
	sched := choiceSchedule
	sched.Unobserved = map[string]bool{"read": true}
	// The implementation reads where the adapter does not see it and
	// finishes.
	r, err := conformance.ReplayContained(context.Background(), m, trace, &scripted{result: "finish"}, []string{"x", "processing"}, sched)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Pinned || r.Steps != 6 {
		t.Fatalf("report %+v", r)
	}
	// Without the declaration the silent read leaves the model at the read
	// node, where it admits no finish.
	_, err = conformance.ReplayContained(context.Background(), m, trace, &scripted{result: "finish"}, []string{"x", "processing"}, choiceSchedule)
	if err == nil || !strings.Contains(err.Error(), "returned finish; the model admits write, read") {
		t.Fatalf("got %v", err)
	}
}

// A silent outcome is a free step: the implementation that skips the call
// and the one that makes it both conform, and the trace's silent events
// inject nothing (ADR-0017).
func TestReplayContainedSilentOutcome(t *testing.T) {
	m := choiceModel(t, "5")
	sched := choiceSchedule
	sched.Effects = map[string]conformance.EffectEvent{}
	for k, v := range choiceSchedule.Effects {
		sched.Effects[k] = v
	}
	sched.Effects["read_found"] = conformance.EffectEvent{Effect: "read", Outcome: "found", Silent: true}
	trace, err := conformance.Scenario(m, "begin", "node1_branch", "read_found", "node4_return", "finish", "bump")
	if err != nil {
		t.Fatal(err)
	}
	for _, effects := range [][]string{nil, {"read"}} {
		r, err := conformance.ReplayContained(context.Background(), m, trace, &scripted{effects: effects, result: "finish"}, []string{"x", "processing"}, sched)
		if err != nil {
			t.Fatalf("effects %v: %v", effects, err)
		}
		if !r.Pinned || r.Steps != 6 {
			t.Fatalf("effects %v: report %+v", effects, r)
		}
	}
	// After the silent step the model admits a read from the state before
	// it, but not a second one.
	_, err = conformance.ReplayContained(context.Background(), m, trace, &scripted{effects: []string{"read", "read"}, result: "finish"}, []string{"x", "processing"}, sched)
	if err == nil || !strings.Contains(err.Error(), "performs read; the model admits") {
		t.Fatalf("got %v", err)
	}
}

// ambiguous is a scripted pending whose call may complete several effects.
type ambiguous struct {
	scriptedPending
	candidates []string
	chosen     string
}

func (a *ambiguous) Candidates() []string { return a.candidates }
func (a *ambiguous) CompleteCandidates(ctx context.Context, admitted []string, inject bool) (map[string]string, error) {
	a.chosen = strings.Join(admitted, ",")
	out := map[string]string{}
	for _, id := range admitted {
		a.effect = id
		o, err := a.scriptedPending.Complete(ctx, inject)
		if err != nil {
			return nil, err
		}
		out[id] = o
	}
	return out, nil
}

type ambiguousAdapter struct {
	scripted
	pending *ambiguous
}

func (a *ambiguousAdapter) Next(ctx context.Context) (conformance.Pending, string, error) {
	if a.running && a.i == 0 && a.pending != nil {
		a.i++
		return a.pending, "", nil
	}
	return a.scripted.Next(ctx)
}

// An ambiguous call completes under every candidate the model admits and
// the frontier keeps each branch; no admitted candidate is a finding
// (ADR-0017). The lazy choice leaves both branches in the frontier, so
// write and read are both admitted.
func TestReplayContainedResolvesCandidates(t *testing.T) {
	m := choiceModel(t, "5")
	trace, err := conformance.Scenario(m, "begin", "node1_branch", "read_found", "node4_return", "finish", "bump")
	if err != nil {
		t.Fatal(err)
	}
	a := &ambiguousAdapter{scripted: scripted{effects: []string{"x"}, result: "finish"}}
	a.pending = &ambiguous{scriptedPending: scriptedPending{s: &a.scripted, effect: "other"}, candidates: []string{"other", "read"}}
	r, err := conformance.ReplayContained(context.Background(), m, trace, a, []string{"x", "processing"}, choiceSchedule)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Pinned || a.pending.chosen != "read" {
		t.Fatalf("report %+v, chosen %q", r, a.pending.chosen)
	}
	a = &ambiguousAdapter{scripted: scripted{effects: []string{"x"}, result: "finish"}}
	a.pending = &ambiguous{scriptedPending: scriptedPending{s: &a.scripted, effect: "other"}, candidates: []string{"other", "another"}}
	_, err = conformance.ReplayContained(context.Background(), m, trace, a, []string{"x", "processing"}, choiceSchedule)
	if err == nil || !strings.Contains(err.Error(), "performs one of other, another; the model admits") {
		t.Fatalf("got %v", err)
	}
	a = &ambiguousAdapter{scripted: scripted{effects: []string{"x"}, result: "finish"}}
	a.pending = &ambiguous{scriptedPending: scriptedPending{s: &a.scripted, effect: "write"}, candidates: []string{"write", "read"}}
	_, err = conformance.ReplayContained(context.Background(), m, trace, a, []string{"x", "processing"}, choiceSchedule)
	if err != nil || a.pending.chosen != "write,read" {
		t.Fatalf("both branches must be kept: %v, chosen %q", err, a.pending.chosen)
	}
}
