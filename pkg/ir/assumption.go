package ir

import "fmt"

// Assumption is one statement about an upstream project that the composed
// model rests on, taken from a BoundaryModel the project names. No run
// checks it; Conformance says how it could be checked (envtest,
// documentation or none) and ConformanceReference where. Component is the
// boundary's name in the composed model, and ID is Component/<assumption
// id>, unique within the document.
type Assumption struct {
	ID                   string     `yaml:"id"`
	Component            string     `yaml:"component"`
	Statement            string     `yaml:"statement"`
	Evidence             Evidence   `yaml:"evidence"`
	Reference            string     `yaml:"reference,omitempty"`
	Conformance          string     `yaml:"conformance"`
	ConformanceReference string     `yaml:"conformanceReference,omitempty"`
	Provenance           Provenance `yaml:"provenance"`
}

// AssumptionID is the document-wide ID of an assumption of a boundary
// component.
func AssumptionID(component, id string) string { return component + "/" + id }

// Validate requires a component, a statement, a conformance kind and an
// evidence kind of declared or assumed: an assumption is never extracted or
// observed, and an unresolved one is not an assumption.
func (a Assumption) Validate() error {
	if a.Component == "" || a.Statement == "" || a.Conformance == "" {
		return fmt.Errorf("assumption %s needs a component, a statement and a conformance kind", a.ID)
	}
	if a.Evidence != Declared && a.Evidence != Assumed {
		return fmt.Errorf("assumption %s has evidence %q; expected declared or assumed", a.ID, a.Evidence)
	}
	return a.Provenance.Validate()
}
