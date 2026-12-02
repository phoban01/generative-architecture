package main

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/goflow"
	"github.com/phoban01/generative-architecture/pkg/model"
)

// TestEffectActionsSurviveRenumbering checks that the outcome actions of an
// effect keep their names when an edit before the effect renumbers the
// process nodes, and that an effect performed twice is told apart by its
// position in source order, not by node id (CON-2).
func TestEffectActionsSurviveRenumbering(t *testing.T) {
	// program lowers a method with one read and two writes of the same
	// effect after shift inserted statements, which move every node id and
	// line.
	program := func(shift int) goflow.Program {
		var nodes []goflow.Node
		for i := 0; i < shift; i++ {
			nodes = append(nodes, goflow.Node{ID: i, Kind: "assign", Line: 10 + i})
		}
		return goflow.Program{Nodes: append(nodes,
			goflow.Node{ID: shift, Kind: "get", Effect: "readSource", Line: 20 + shift},
			goflow.Node{ID: shift + 1, Kind: "update", Effect: "writeTarget", Line: 30 + shift},
			goflow.Node{ID: shift + 2, Kind: "update", Effect: "writeTarget", Line: 40 + shift},
		)}
	}
	names := func(p goflow.Program) (effects, steps []string) {
		var spec model.Spec
		for _, n := range p.Nodes {
			for _, outcome := range []string{"ok", "error"} {
				spec.Actions = append(spec.Actions, model.Action{Name: fmt.Sprintf("node%d_%s", n.ID, outcome)})
			}
		}
		renameEffectActions(&spec, p)
		for _, a := range spec.Actions {
			if strings.HasPrefix(a.Name, "node") {
				steps = append(steps, a.Name)
			} else {
				effects = append(effects, a.Name)
			}
		}
		sort.Strings(effects)
		return effects, steps
	}
	before, _ := names(program(0))
	after, steps := names(program(3))
	if want := []string{"readSource_error", "readSource_ok", "writeTarget_1_error", "writeTarget_1_ok", "writeTarget_2_error", "writeTarget_2_ok"}; !slices.Equal(before, want) {
		t.Fatalf("effect actions %v, want %v", before, want)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("effect actions changed with the node ids:\n%v\n%v", before, after)
	}
	if len(steps) != 6 || steps[0] != "node0_ok" {
		t.Fatalf("inserted steps keep their node names: %v", steps)
	}
}
