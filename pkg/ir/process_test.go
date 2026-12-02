package ir

import (
	"reflect"
	"testing"
)

func TestEffectActionsNameRepeatedEffectsBySourceOrder(t *testing.T) {
	p := Process{Nodes: []Node{
		{ID: "0", Kind: NodeReturn},
		{ID: "5", Kind: NodeEffect, Effect: "patch", Source: Source{Line: 40}},
		{ID: "2", Kind: NodeEffect, Effect: "read", Source: Source{Line: 10}},
		{ID: "3", Kind: NodeEffect, Effect: "patch", Source: Source{Line: 20}},
	}}
	want := map[string]string{"2": "read", "3": "patch_1", "5": "patch_2"}
	if got := p.EffectActions(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for action, id := range map[string]string{"node0_return": "0", "read_found": "2", "patch_1_ok": "3", "patch_2_error": "5", "enqueue": "", "node9_x": "", "patch_ok": ""} {
		n, ok := p.ActionNode(action)
		if n.ID != id || ok != (id != "") {
			t.Errorf("ActionNode(%q) = %q, %v", action, n.ID, ok)
		}
	}
}

func TestEffectOutcome(t *testing.T) {
	effects := map[string]bool{"read": true, "patch": true, "read_source": true}
	is := func(id string) bool { return effects[id] }
	for action, want := range map[string][2]string{
		"read_found":       {"read", "found"},
		"patch_2_error":    {"patch", "error"},
		"read_source_ok":   {"read_source", "ok"},
		"read_source_1_ok": {"read_source", "ok"},
		"node3_read":       {"", ""},
		"enqueue":          {"", ""},
		"patch_":           {"", ""},
	} {
		effect, outcome, ok := EffectOutcome(action, is)
		if effect != want[0] || outcome != want[1] || ok != (want[0] != "") {
			t.Errorf("EffectOutcome(%q) = %q, %q, %v", action, effect, outcome, ok)
		}
	}
}
