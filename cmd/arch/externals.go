package main

import (
	"fmt"

	"github.com/phoban01/generative-architecture/pkg/goflow"
	"github.com/phoban01/generative-architecture/pkg/ir"
	"github.com/phoban01/generative-architecture/pkg/project"
)

// loadExternals reads the ExternalEffects documents the project names and
// keys their effects by callee (ARCH-13). A target declared in two documents
// is an error.
func loadExternals(p project.Project) (map[goflow.Callee]ir.Effect, error) {
	out := map[goflow.Callee]ir.Effect{}
	for _, rel := range p.Spec.Externals {
		path, err := p.Resolve(rel)
		if err != nil {
			return nil, err
		}
		effects, err := goflow.ReadExternalEffects(path)
		if err != nil {
			return nil, err
		}
		for c, e := range effects {
			if prior, dup := out[c]; dup {
				return nil, fmt.Errorf("%s: external effects %s and %s declare the same target %s", rel, prior.ID, e.ID, c)
			}
			out[c] = e
		}
	}
	return out, nil
}

// externalEffects lists the external effects a program performs, as IR
// effects of the controller: declared evidence, the controller as actor.
func externalEffects(c ir.Controller, program goflow.Program, external map[goflow.Callee]ir.Effect) []ir.Effect {
	byID := goflow.ExternalByID(external)
	seen := map[string]bool{}
	var out []ir.Effect
	for _, n := range program.Nodes {
		if n.Kind != goflow.KindEffect || seen[n.Effect] {
			continue
		}
		e, ok := byID[n.Effect]
		if !ok {
			continue
		}
		seen[n.Effect] = true
		e.Actor = c.ID
		e.Provenance = c.Provenance
		out = append(out, e)
	}
	return out
}
