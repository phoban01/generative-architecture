package model

import (
	"testing"

	"github.com/phoban01/generative-architecture/pkg/expr"
)

func TestStepperAgreesWithCompiled(t *testing.T) {
	m, err := Compile(Spec{Name: "Counter", State: map[string]Variable{"count": {Type: "int", Initial: "0"}}, Actions: []Action{
		{Name: "increment", Guard: "count < 2", Updates: map[string]expr.Expression{"count": "count + 1"}},
		{Name: "reset", Guard: "count == 2", Updates: map[string]expr.Expression{"count": "0"}},
	}, Properties: []Property{{Name: "bounded", Expression: "count <= 1"}}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.Stepper()
	if err != nil {
		t.Fatal(err)
	}
	state, _ := m.Initial()
	if ok, err := s.Enabled(state, "reset"); err != nil || ok {
		t.Fatalf("reset enabled at 0: %v %v", ok, err)
	}
	if _, err := s.Enabled(state, "missing"); err == nil {
		t.Fatal("unknown action accepted")
	}
	want, _ := m.Next(state, "increment")
	got, err := s.Next(state, "increment")
	if err != nil || got["count"] != want["count"] {
		t.Fatalf("Next: got %v want %v (%v)", got, want, err)
	}
	if _, err := s.Next(state, "reset"); err == nil {
		t.Fatal("disabled action applied")
	}
	two, _ := s.Next(got, "increment")
	if err := s.Check(two, "increment"); err == nil {
		t.Fatal("violation not reported")
	}
	if err := s.Check(got, "increment"); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(s.Actions()) != 2 {
		t.Fatalf("actions %v", s.Actions())
	}
}
