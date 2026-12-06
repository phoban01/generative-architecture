package model

import (
	"fmt"

	"github.com/phoban01/generative-architecture/pkg/expr"
)

// Stepper evaluates one compiled model with a cached CEL environment, so a
// replay that explores many states does not pay for a new environment per
// step. It evaluates the original CEL exactly as Next, Check and
// Violations do. A Stepper is not safe for concurrent use.
type Stepper struct {
	m *Compiled
	e *expr.Evaluator
}

// Stepper returns a stepper over m.
func (m *Compiled) Stepper() (*Stepper, error) {
	e, err := expr.NewEvaluator()
	if err != nil {
		return nil, err
	}
	return &Stepper{m: m, e: e}, nil
}

// Actions lists the model's actions in declaration order.
func (s *Stepper) Actions() []Action {
	return append([]Action(nil), s.m.spec.Actions...)
}

// Enabled reports whether the action named action is enabled in state.
func (s *Stepper) Enabled(state map[string]any, action string) (bool, error) {
	vars := s.m.vars(state)
	for _, a := range s.m.spec.Actions {
		if a.Name != action {
			continue
		}
		enabled, err := s.e.Eval(a.Guard, vars)
		if err != nil {
			return false, err
		}
		return enabled == true, nil
	}
	return false, fmt.Errorf("unknown action %s", action)
}

// Next applies action to state, as Compiled.Next does.
func (s *Stepper) Next(state map[string]any, action string) (map[string]any, error) {
	vars := s.m.vars(state)
	for _, a := range s.m.spec.Actions {
		if a.Name != action {
			continue
		}
		enabled, err := s.e.Eval(a.Guard, vars)
		if err != nil {
			return nil, err
		}
		if enabled != true {
			return nil, fmt.Errorf("action %s disabled", action)
		}
		out := make(map[string]any, len(state))
		for k, v := range state {
			out[k] = v
		}
		for name, update := range a.Updates {
			v, err := s.e.Eval(update, vars)
			if err != nil {
				return nil, err
			}
			out[name] = v
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown action %s", action)
}

// Check reports the first violated property, as Compiled.Check does.
func (s *Stepper) Check(state map[string]any, event string) error {
	vars := s.m.vars(state)
	vars["event"] = event
	for _, p := range s.m.spec.Properties {
		v, err := s.e.Eval(p.Expression, vars)
		if err != nil {
			return err
		}
		if v != true {
			return &PropertyViolation{Property: p.Name, State: state, Event: event}
		}
	}
	return nil
}
