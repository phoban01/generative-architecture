package conformance

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/phoban01/generative-architecture/pkg/model"
)

// A contained replay (ADR-0016) follows the trace's schedule of
// environment and runtime events but lets the controller take its own path
// through each invocation. The model's choice locals are free: the replay
// keeps every model state the trace's events and the controller's observed
// effects admit, and fails only when no admitted path explains an observed
// effect, the controller's result or the state it leaves.

// Observer drives an implementation whose controller decides on its own
// which path to take. Apply handles the environment and runtime events the
// schedule routes to it; Begin starts an invocation; Next waits for the
// controller's next observable step.
type Observer interface {
	Adapter
	// Begin starts an invocation of the controller.
	Begin(ctx context.Context) error
	// Next waits for the controller's next observable step: a pending
	// effect boundary, or the finish event of the controller's result when
	// the invocation returned.
	Next(ctx context.Context) (Pending, string, error)
}

// Pending is an effect boundary the controller reached and waits at.
type Pending interface {
	// Effect is the effect the controller performs.
	Effect() string
	// Complete executes the call, or injects a transient error instead
	// when inject is set, and returns the outcome name the result
	// classifies as.
	Complete(ctx context.Context, inject bool) (string, error)
}

// Ambiguous is a Pending whose call may complete one of several effects:
// an inner call of a helper shape that several shapes of the resource
// cover, or a read with a descriptor of its own that a shape covers too
// (ADR-0017). The replay keeps the candidates the model admits, completes
// the call under all of them and steps the frontier under each; the
// next observation prunes the wrong ones.
type Ambiguous interface {
	Pending
	// Candidates lists the effects the call may complete; Effect is the
	// first of them.
	Candidates() []string
	// CompleteCandidates executes the call, or injects a transient error
	// instead when inject is set, as each of the admitted effects, and
	// names the outcome the result classifies as for each.
	CompleteCandidates(ctx context.Context, admitted []string, inject bool) (map[string]string, error)
}

// EffectEvent is one effect outcome action of the model: the effect it
// completes, the outcome it names and whether it injects an error.
type EffectEvent struct {
	Effect  string
	Outcome string
	Error   bool
	// Silent marks a success outcome the implementation reaches without a
	// call, so the replay cannot observe it: the frontier closes under it
	// as under a process step (ADR-0017).
	Silent bool
}

// Schedule classifies the actions of a model for a contained replay.
type Schedule struct {
	// Begin is the action that starts an invocation.
	Begin string
	// Finish lists the actions that end an invocation, one per result of
	// the controller.
	Finish []string
	// Effects maps each effect outcome action to its effect and outcome.
	Effects map[string]EffectEvent
	// Unobserved names the effects the implementation performs where the
	// adapter cannot observe them, such as methods of concrete types the
	// replay cannot gate: the frontier closes under every outcome of such
	// an effect, so its outcome is free (ADR-0016).
	Unobserved map[string]bool
	// Counter is the program counter variable of the process; "pc" when
	// empty.
	Counter string
}

// Contained is the report of a contained replay.
type Contained struct {
	Report
	// Pinned is set when the trace's own states were admitted at every
	// checkpoint: the controller took the path the trace fixed.
	Pinned bool
	// Divergence is the trace step at which the controller's path first
	// left the trace's, 0 when Pinned.
	Divergence int
	// Exhausted is the trace step whose event no admitted state enabled,
	// so the rest of the schedule did not apply; 0 when the whole trace
	// was followed.
	Exhausted int
	// Free lists the choice locals whose values the final admitted states
	// disagree on: decisions the run did not pin.
	Free []string
}

// choicePrefix names the environment's choice actions, choose_<local>_<k>.
const choicePrefix = "choose_"

// defaultCounter is the program counter variable of a composed process.
const defaultCounter = "pc"

// contained is the state of one contained replay.
type contained struct {
	s       *model.Stepper
	sched   Schedule
	obs     Observer
	fields  []string
	actions []model.Action
	// kinds classifies each action; choices maps a choose action to its
	// local; reads lists, per process action, the choice locals its guard
	// or updates mention; atPC indexes process actions by the pc they run
	// at.
	kinds   map[string]actionKind
	choices map[string]string
	locals  []string
	reads   map[string][]string
	atPC    map[int64][]model.Action
	finish  map[string]bool
	counter string
	report  Contained
}

type actionKind int

const (
	kindEnvironment actionKind = iota
	kindBegin
	kindFinish
	kindChoice
	kindStep
	kindEffect
)

// ReplayContained replays trace through obs under sched, comparing the
// observed fields after every scheduled event and every invocation. The
// error, when any, is a *Failure as for Replay.
func ReplayContained(ctx context.Context, m *model.Compiled, trace Trace, obs Observer, fields []string, sched Schedule) (Contained, error) {
	c := &contained{sched: sched, obs: obs, fields: fields, report: Contained{Report: Report{Coverage: map[string]int{}}}}
	if len(fields) == 0 {
		return c.report, fail(CategoryTool, 0, "", fmt.Errorf("observable fields required"))
	}
	if trace.Status != "ok" || len(trace.States) == 0 || trace.States[0].Event != "init" {
		return c.report, fail(CategoryTool, 0, "", fmt.Errorf("expected an ok trace beginning at init"))
	}
	var err error
	if c.s, err = m.Stepper(); err != nil {
		return c.report, fail(CategoryTool, 0, "", err)
	}
	if err := c.classify(); err != nil {
		return c.report, fail(CategoryTool, 0, "", err)
	}
	initial, err := m.Initial()
	if err != nil {
		return c.report, fail(CategoryTool, 0, "", err)
	}
	frontier := []map[string]any{initial}
	if !reflect.DeepEqual(initial, trace.States[0].Values) {
		return c.report, fail(CategoryConformance, 0, "init", fmt.Errorf("CEL/trace mismatch at step 0"))
	}
	if frontier, err = c.observe(ctx, frontier, 0, "init"); err != nil {
		return c.report, err
	}
	c.report.Pinned = true
	for i := 1; i < len(trace.States); i++ {
		if err := ctx.Err(); err != nil {
			return c.report, fail(CategoryTool, i, trace.States[i].Event, err)
		}
		event := trace.States[i].Event
		switch c.kinds[event] {
		case kindChoice, kindStep, kindEffect:
			// Free or observed: the controller takes these on its own.
			c.report.Steps = i
			continue
		case kindFinish:
			return c.report, fail(CategoryConformance, i, event, fmt.Errorf("step %d: %s ends no invocation", i, event))
		case kindBegin:
			end := c.invocationEnd(trace, i)
			if frontier, err = c.invoke(ctx, frontier, trace, i, end); err != nil {
				return c.report, err
			}
			if end < 0 {
				c.report.Steps = len(trace.States) - 1
				return c.report, nil
			}
			c.checkpoint(frontier, trace, end)
			i = end
		default:
			next, err := c.step(frontier, event)
			if err != nil {
				return c.report, fail(CategoryTool, i, event, err)
			}
			if len(next) == 0 {
				c.report.Exhausted = i
				return c.report, nil
			}
			if err := c.safety(next, i, event); err != nil {
				return c.report, err
			}
			if err := c.obs.Apply(ctx, event); err != nil {
				return c.report, fail("", i, event, fmt.Errorf("adapter step %d (%s): %w", i, event, err))
			}
			c.report.Coverage[event]++
			if frontier, err = c.observe(ctx, next, i, event); err != nil {
				return c.report, err
			}
			c.checkpoint(frontier, trace, i)
		}
		c.report.Steps = i
	}
	c.report.Free = c.free(frontier)
	return c.report, nil
}

// classify sorts the model's actions into the kinds the replay treats
// differently and indexes the process actions by program counter.
func (c *contained) classify() error {
	c.actions = c.s.Actions()
	c.kinds = map[string]actionKind{}
	c.choices = map[string]string{}
	c.reads = map[string][]string{}
	c.atPC = map[int64][]model.Action{}
	c.finish = map[string]bool{}
	c.counter = c.sched.Counter
	if c.counter == "" {
		c.counter = defaultCounter
	}
	pcGuard := regexp.MustCompile(`\b` + regexp.QuoteMeta(c.counter) + ` == (-?\d+)\b`)
	for _, f := range c.sched.Finish {
		c.finish[f] = true
	}
	known := map[string]bool{}
	for _, a := range c.actions {
		known[a.Name] = true
		switch {
		case a.Name == c.sched.Begin:
			c.kinds[a.Name] = kindBegin
		case c.finish[a.Name]:
			c.kinds[a.Name] = kindFinish
		case c.sched.Effects[a.Name].Effect != "" && (c.sched.Unobserved[c.sched.Effects[a.Name].Effect] || c.sched.Effects[a.Name].Silent):
			c.kinds[a.Name] = kindStep
		case c.sched.Effects[a.Name].Effect != "":
			c.kinds[a.Name] = kindEffect
		case strings.HasPrefix(a.Name, choicePrefix):
			local := strings.TrimPrefix(a.Name, choicePrefix)
			if k := strings.LastIndex(local, "_"); k > 0 {
				local = local[:k]
			}
			c.kinds[a.Name] = kindChoice
			c.choices[a.Name] = local
		default:
			if _, ok := NodeID(a.Name); ok {
				c.kinds[a.Name] = kindStep
			}
		}
	}
	if c.sched.Begin == "" || !known[c.sched.Begin] {
		return fmt.Errorf("schedule: begin action %q is not an action of the model", c.sched.Begin)
	}
	for _, f := range c.sched.Finish {
		if !known[f] {
			return fmt.Errorf("schedule: finish action %q is not an action of the model", f)
		}
	}
	for name, e := range c.sched.Effects {
		if !known[name] {
			return fmt.Errorf("schedule: effect action %q is not an action of the model", name)
		}
		if e.Outcome == "" {
			return fmt.Errorf("schedule: effect action %q names no outcome", name)
		}
	}
	seen := map[string]bool{}
	for _, local := range c.choices {
		if !seen[local] {
			seen[local] = true
			c.locals = append(c.locals, local)
		}
	}
	sort.Strings(c.locals)
	mentions := map[string]*regexp.Regexp{}
	for _, local := range c.locals {
		mentions[local] = regexp.MustCompile(`\b` + regexp.QuoteMeta(local) + `\b`)
	}
	for _, a := range c.actions {
		k := c.kinds[a.Name]
		if k != kindStep && k != kindEffect && k != kindFinish {
			continue
		}
		text := string(a.Guard)
		for _, u := range a.Updates {
			text += " " + string(u)
		}
		for _, local := range c.locals {
			if mentions[local].MatchString(text) {
				c.reads[a.Name] = append(c.reads[a.Name], local)
			}
		}
		if m := pcGuard.FindStringSubmatch(string(a.Guard)); m != nil {
			var pc int64
			fmt.Sscan(m[1], &pc)
			c.atPC[pc] = append(c.atPC[pc], a)
		}
	}
	return nil
}

// invocationEnd finds the trace step of the finish event of the invocation
// that begins at step begin, or -1 when the trace ends first.
func (c *contained) invocationEnd(trace Trace, begin int) int {
	for i := begin + 1; i < len(trace.States); i++ {
		if c.kinds[trace.States[i].Event] == kindFinish {
			return i
		}
	}
	return -1
}

// invoke runs one invocation: it applies the begin event, starts the
// controller and follows its effects and result through the model, with
// the choice locals free. The trace's own effect events between begin and
// end decide which effects get an injected error.
func (c *contained) invoke(ctx context.Context, frontier []map[string]any, trace Trace, begin, end int) ([]map[string]any, error) {
	event := trace.States[begin].Event
	next, err := c.step(frontier, event)
	if err != nil {
		return nil, fail(CategoryTool, begin, event, err)
	}
	if len(next) == 0 {
		c.report.Exhausted = begin
		return frontier, nil
	}
	if err := c.safety(next, begin, event); err != nil {
		return nil, err
	}
	if err := c.obs.Begin(ctx); err != nil {
		return nil, fail("", begin, event, fmt.Errorf("adapter step %d (%s): %w", begin, event, err))
	}
	c.report.Coverage[event]++
	// The trace's effect events in order; the next one of the effect a
	// call completes says whether to inject its error.
	var upcoming []EffectEvent
	last := end
	if last < 0 {
		last = len(trace.States)
	}
	for i := begin + 1; i < last; i++ {
		if e, ok := c.sched.Effects[trace.States[i].Event]; ok && !e.Silent {
			upcoming = append(upcoming, e)
		}
	}
	frontier = next
	for {
		if frontier, err = c.closure(frontier); err != nil {
			return nil, fail(CategoryTool, begin, event, err)
		}
		pending, finish, err := c.obs.Next(ctx)
		if err != nil {
			return nil, fail("", begin, event, fmt.Errorf("invocation at step %d: %w", begin, err))
		}
		if pending == nil {
			if !c.finish[finish] {
				return nil, fail(CategoryTool, begin, event, fmt.Errorf("the adapter reported result %q, which is not a finish event", finish))
			}
			next, err := c.step(frontier, finish)
			if err != nil {
				return nil, fail(CategoryTool, begin, event, err)
			}
			if len(next) == 0 {
				return nil, fail(CategoryConformance, begin, event, fmt.Errorf("invocation at step %d returned %s; the model admits %s", begin, finish, c.admitted(frontier)))
			}
			if err := c.safety(next, begin, finish); err != nil {
				return nil, err
			}
			c.report.Coverage[finish]++
			return c.observe(ctx, next, begin, finish)
		}
		effectID := pending.Effect()
		candidates := []string{effectID}
		amb, ambiguous := pending.(Ambiguous)
		if ambiguous && len(amb.Candidates()) > 0 {
			candidates = amb.Candidates()
		}
		var admitted []string
		for _, id := range candidates {
			if c.admits(frontier, id) {
				admitted = append(admitted, id)
			}
		}
		if len(admitted) == 0 {
			performs := effectID
			if len(candidates) > 1 {
				performs = "one of " + strings.Join(candidates, ", ")
			}
			return nil, fail(CategoryConformance, begin, event, fmt.Errorf("invocation at step %d performs %s; the model admits %s", begin, performs, c.admitted(frontier)))
		}
		inject := false
		for i, e := range upcoming {
			if slices.Contains(admitted, e.Effect) {
				inject = e.Error
				upcoming = slices.Delete(upcoming, i, i+1)
				break
			}
		}
		var outcomes map[string]string
		if ambiguous {
			outcomes, err = amb.CompleteCandidates(ctx, admitted, inject)
		} else {
			var outcome string
			outcome, err = pending.Complete(ctx, inject)
			outcomes = map[string]string{effectID: outcome}
		}
		if err != nil {
			return nil, fail("", begin, event, fmt.Errorf("invocation at step %d, effect %s: %w", begin, strings.Join(admitted, " or "), err))
		}
		var next []map[string]any
		applied := ""
		for _, a := range c.actions {
			e := c.sched.Effects[a.Name]
			if o, ok := outcomes[e.Effect]; !ok || e.Outcome != o {
				continue
			}
			states, err := c.step(frontier, a.Name)
			if err != nil {
				return nil, fail(CategoryTool, begin, event, err)
			}
			if len(states) > 0 {
				applied = a.Name
				c.report.Coverage[a.Name]++
			}
			next = append(next, states...)
		}
		if len(next) == 0 {
			var completed []string
			for _, id := range admitted {
				completed = append(completed, id+" with "+outcomes[id])
			}
			return nil, fail(CategoryConformance, begin, event, fmt.Errorf("invocation at step %d: effect %s, which the model does not admit here", begin, strings.Join(completed, " or ")))
		}
		if err := c.safety(next, begin, applied); err != nil {
			return nil, err
		}
		frontier = dedupe(next)
	}
}

// closure extends the frontier with every state the process steps and the
// choices reach without an observable event. A choice local is set only
// where a process action at the current program counter reads it.
func (c *contained) closure(frontier []map[string]any) ([]map[string]any, error) {
	out := dedupe(frontier)
	seen := map[string]bool{}
	for _, s := range out {
		seen[key(s)] = true
	}
	for i := 0; i < len(out); i++ {
		s := out[i]
		var candidates []string
		pc, _ := s[c.counter].(int64)
		for _, a := range c.atPC[pc] {
			if c.kinds[a.Name] == kindStep {
				candidates = append(candidates, a.Name)
			}
			for _, local := range c.reads[a.Name] {
				for name, l := range c.choices {
					if l == local {
						candidates = append(candidates, name)
					}
				}
			}
		}
		sort.Strings(candidates)
		for _, name := range candidates {
			enabled, err := c.s.Enabled(s, name)
			if err != nil {
				return nil, err
			}
			if !enabled {
				continue
			}
			n, err := c.s.Next(s, name)
			if err != nil {
				return nil, err
			}
			if k := key(n); !seen[k] {
				seen[k] = true
				out = append(out, n)
			}
		}
	}
	return out, nil
}

// step applies action to every state of the frontier that enables it.
func (c *contained) step(frontier []map[string]any, action string) ([]map[string]any, error) {
	var out []map[string]any
	for _, s := range frontier {
		enabled, err := c.s.Enabled(s, action)
		if err != nil {
			return nil, err
		}
		if !enabled {
			continue
		}
		n, err := c.s.Next(s, action)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return dedupe(out), nil
}

// admits reports whether some state of the frontier enables an outcome of
// effectID.
func (c *contained) admits(frontier []map[string]any, effectID string) bool {
	for _, a := range c.actions {
		if c.sched.Effects[a.Name].Effect != effectID {
			continue
		}
		for _, s := range frontier {
			if ok, _ := c.s.Enabled(s, a.Name); ok {
				return true
			}
		}
	}
	return false
}

// admitted names the effects and results some state of the frontier
// enables, for a mismatch message.
func (c *contained) admitted(frontier []map[string]any) string {
	seen := map[string]bool{}
	var names []string
	for _, a := range c.actions {
		k := c.kinds[a.Name]
		if k != kindEffect && k != kindFinish {
			continue
		}
		name := a.Name
		if k == kindEffect {
			name = c.sched.Effects[a.Name].Effect
		}
		if seen[name] {
			continue
		}
		for _, s := range frontier {
			if ok, _ := c.s.Enabled(s, a.Name); ok {
				seen[name] = true
				names = append(names, name)
				break
			}
		}
	}
	if len(names) == 0 {
		return "nothing"
	}
	return strings.Join(names, ", ")
}

// safety checks the properties on every state reached.
func (c *contained) safety(states []map[string]any, step int, event string) error {
	for _, s := range states {
		if err := c.s.Check(s, event); err != nil {
			return fail(CategorySafety, step, event, fmt.Errorf("step %d: %w", step, err))
		}
	}
	return nil
}

// observe projects the implementation and keeps the states that agree
// with it on the observed fields.
func (c *contained) observe(ctx context.Context, frontier []map[string]any, step int, event string) ([]map[string]any, error) {
	actual, err := c.obs.Project(ctx)
	if err != nil {
		return nil, fail("", step, event, fmt.Errorf("adapter projection at step %d (%s): %w", step, event, err))
	}
	var kept []map[string]any
	for _, s := range frontier {
		projected := map[string]any{}
		for _, f := range c.fields {
			v, ok := s[f]
			if !ok {
				return nil, fail(CategoryTool, step, event, fmt.Errorf("unknown observation field %s", f))
			}
			projected[f] = v
		}
		if reflect.DeepEqual(projected, actual) {
			kept = append(kept, s)
		}
	}
	if len(kept) == 0 {
		var differ []string
		for _, f := range c.fields {
			same := false
			for _, s := range frontier {
				if reflect.DeepEqual(s[f], actual[f]) {
					same = true
					break
				}
			}
			if !same {
				differ = append(differ, f)
			}
		}
		return nil, fail(CategoryConformance, step, event, fmt.Errorf("conformance mismatch at step %d (%s): no admitted state projects to %v; no candidate agrees on %v", step, event, actual, differ))
	}
	return kept, nil
}

// checkpoint records whether the trace's state at step is still admitted,
// choice locals aside.
func (c *contained) checkpoint(frontier []map[string]any, trace Trace, step int) {
	if !c.report.Pinned {
		return
	}
	want := trace.States[step].Values
	for _, s := range frontier {
		if c.sameButChoices(s, want) {
			return
		}
	}
	c.report.Pinned = false
	c.report.Divergence = step
}

// sameButChoices compares two states on every variable but the choice
// locals.
func (c *contained) sameButChoices(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	choice := map[string]bool{}
	for _, l := range c.locals {
		choice[l] = true
	}
	for k, v := range a {
		if choice[k] {
			continue
		}
		if w, ok := b[k]; !ok || !reflect.DeepEqual(v, w) {
			return false
		}
	}
	return true
}

// free lists the choice locals the frontier's states disagree on.
func (c *contained) free(frontier []map[string]any) []string {
	var out []string
	for _, l := range c.locals {
		values := map[string]bool{}
		for _, s := range frontier {
			b, _ := json.Marshal(s[l])
			values[string(b)] = true
		}
		if len(values) > 1 {
			out = append(out, l)
		}
	}
	return out
}

// key is a canonical encoding of a state, for deduplication.
func key(s map[string]any) string {
	b, err := json.Marshal(s)
	if err != nil {
		return fmt.Sprintf("%v", s)
	}
	return string(b)
}

// dedupe drops repeated states, keeping the first of each.
func dedupe(states []map[string]any) []map[string]any {
	seen := map[string]bool{}
	var out []map[string]any
	for _, s := range states {
		k := key(s)
		if !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	return out
}
