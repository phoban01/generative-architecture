// Package abstraction loads the Abstraction document: the declared, reviewable
// step from Kubernetes objects to bounded model state (ADR-0005). The same
// document drives model state generation and replay projection.
package abstraction

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/phoban01/generative-architecture/pkg/expr"
	"github.com/phoban01/generative-architecture/pkg/ir"
	"github.com/phoban01/generative-architecture/pkg/krm"
	"github.com/phoban01/generative-architecture/pkg/model"
)

// Kind is the KRM kind of an abstraction document.
const Kind = "Abstraction"

// Model types a field or local may take.
const (
	TypeString = "string"
	TypeBool   = "bool"
	TypeInt    = "int"
)

var (
	// TypeList is the ordered list of object identities a controller holds
	// as a local, or writes to a field such as status.active
	// (ADR-0011). A list field has no value domain.
	TypeList = expr.ListOfString
	types    = map[string]bool{TypeString: true, TypeBool: true, TypeInt: true}
	// Object ids and path elements carry no underscore so derived names
	// split back unambiguously; locals are ordinary model identifiers.
	identifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)
	localName  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
)

// Object is one bounded object of a resource that enters the model.
type Object struct {
	ID        string `yaml:"id"`
	Namespace string `yaml:"namespace,omitempty"`
	Name      string `yaml:"name"`
}

// Field selects one JSON path of a resource and gives it a model type.
//
// Path elements are identifiers or map keys. A map key is the last element
// of a path of at least two elements, written as a double-quoted string
// with Go escapes, such as '"app.config/key"' in YAML. It may hold any
// non-empty string. The element after metadata.annotations or
// metadata.labels may also be written unquoted. A field whose path holds a
// map key cannot be named by its path and declares Name instead. JSONPath
// gives the object keys a path selects.
type Field struct {
	Path []string `yaml:"path"`
	Type string   `yaml:"type"`
	// Name, an identifier, names the field in derived variables and in
	// valueDomains in place of its path. It is required when the path holds
	// a map key and optional otherwise.
	Name string `yaml:"name,omitempty"`
	// Equals makes the field a predicate on a string: the value at Path is
	// read as a string and the model sees the bool whether it equals this
	// string literal (written like a valueDomains entry). An absent value
	// does not equal it. A predicate field has type bool.
	Equals string `yaml:"equals,omitempty"`
}

// Key names the field in derived variables and valueDomains: its Name when
// declared, otherwise its path joined with dots.
func (f Field) Key() string {
	if f.Name != "" {
		return f.Name
	}
	return PathKey(f.Path)
}

// Compared is the string a predicate field compares the value at its path
// to; ok is false when the field is not a valid predicate.
func (f Field) Compared() (value string, ok bool) {
	if f.Equals == "" {
		return "", false
	}
	v, err := strconv.Unquote(f.Equals)
	return v, err == nil
}

// Reference says that a field of this resource names an object of another.
// Reference says that a field of the resource names an object of another
// declared resource by metadata.name. With Owner set, the reference is the
// controller owner reference instead: the metadata.ownerReferences entry
// with controller true must name a declared object of the target kind, and
// Path is empty.
type Reference struct {
	Path      []string `yaml:"path"`
	TargetGVK ir.GVK   `yaml:"targetGVK"`
	Owner     bool     `yaml:"owner,omitempty"`
}

// Resource declares which objects and fields of one kind enter the model.
type Resource struct {
	GVK          ir.GVK              `yaml:"gvk"`
	Objects      []Object            `yaml:"objects"`
	Fields       []Field             `yaml:"fields,omitempty"`
	ValueDomains map[string][]string `yaml:"valueDomains,omitempty"`
	Identity     [][]string          `yaml:"identity,omitempty"`
	References   []Reference         `yaml:"references,omitempty"`
}

// Local is a controller-local model variable that is not object state.
type Local struct {
	Name string `yaml:"name"`
	Type string `yaml:"type"`
	// Values lists the values a local takes when the environment chooses
	// it (ADR-0012): CEL literals of its type. A bool local needs none.
	Values []string `yaml:"values,omitempty"`
}

// Bounds limit the population and the run length of the model.
type Bounds struct {
	MaxObjectsPerResource int `yaml:"maxObjectsPerResource,omitempty"`
	MaxInvocations        int `yaml:"maxInvocations,omitempty"`
}

// Spec is the payload of an Abstraction document.
type Spec struct {
	Resources []Resource `yaml:"resources"`
	Locals    []Local    `yaml:"locals,omitempty"`
	Bounds    Bounds     `yaml:"bounds,omitempty"`
	// Excludes lists behaviours the abstraction deliberately leaves out, so
	// reports can repeat them.
	Excludes []string `yaml:"excludes,omitempty"`
}

// Abstraction is a loaded document.
type Abstraction struct {
	Name string
	Spec Spec
}

// Load reads and validates an Abstraction document.
func Load(path string) (Abstraction, error) {
	var a Abstraction
	meta, err := krm.Read(path, Kind, &a.Spec)
	if err != nil {
		return a, err
	}
	a.Name = meta.Name
	return a, a.Validate()
}

// PathKey joins a field path the way valueDomains keys of unnamed fields are
// written (see Field.Key).
func PathKey(path []string) string { return strings.Join(path, ".") }

// Validate checks types, populations, domains, references and bounds.
func (a Abstraction) Validate() error {
	s := a.Spec
	if len(s.Resources) == 0 {
		return fmt.Errorf("abstraction %s: at least one resource is required", a.Name)
	}
	known := map[ir.GVK]bool{}
	for _, r := range s.Resources {
		if err := r.GVK.Validate(); err != nil {
			return fmt.Errorf("abstraction %s: %w", a.Name, err)
		}
		if known[r.GVK] {
			return fmt.Errorf("abstraction %s: resource %s declared twice", a.Name, r.GVK)
		}
		known[r.GVK] = true
	}
	seenVars := map[string]bool{}
	for _, r := range s.Resources {
		where := fmt.Sprintf("abstraction %s, resource %s", a.Name, r.GVK)
		if len(r.Objects) == 0 {
			return fmt.Errorf("%s: at least one object is required", where)
		}
		if s.Bounds.MaxObjectsPerResource > 0 && len(r.Objects) > s.Bounds.MaxObjectsPerResource {
			return fmt.Errorf("%s: %d objects exceed bounds.maxObjectsPerResource %d", where, len(r.Objects), s.Bounds.MaxObjectsPerResource)
		}
		ids := map[string]bool{}
		for _, o := range r.Objects {
			if !identifier.MatchString(o.ID) {
				return fmt.Errorf("%s: object id %q must be an identifier", where, o.ID)
			}
			if ids[o.ID] {
				return fmt.Errorf("%s: duplicate object id %q", where, o.ID)
			}
			ids[o.ID] = true
			if o.Name == "" {
				return fmt.Errorf("%s: object %s has no name", where, o.ID)
			}
		}
		paths := map[string]bool{}
		for i, f := range r.Fields {
			key, err := validField(f)
			if err != nil {
				return fmt.Errorf("%s: fields[%d]: %w", where, i, err)
			}
			if !types[f.Type] && f.Type != TypeList {
				return fmt.Errorf("%s: field %s has unknown type %q; expected string, bool, int or list(string)", where, key, f.Type)
			}
			if paths[key] {
				return fmt.Errorf("%s: field %s declared twice", where, key)
			}
			if f.Type == TypeList && len(r.ValueDomains[key]) > 0 {
				return fmt.Errorf("%s: field %s is a list; the controller writes it, so it takes no value domain", where, key)
			}
			paths[key] = true
		}
		for key, values := range r.ValueDomains {
			if !paths[key] {
				return fmt.Errorf("%s: valueDomains names undeclared field %s", where, key)
			}
			if len(values) == 0 {
				return fmt.Errorf("%s: value domain of %s is empty", where, key)
			}
		}
		for i, p := range r.Identity {
			if _, err := validPath(p); err != nil {
				return fmt.Errorf("%s: identity[%d]: %w", where, i, err)
			}
		}
		for i, ref := range r.References {
			key := "owner"
			if ref.Owner {
				if len(ref.Path) != 0 {
					return fmt.Errorf("%s: references[%d]: an owner reference takes no path", where, i)
				}
			} else {
				k, err := validPath(ref.Path)
				if err != nil {
					return fmt.Errorf("%s: references[%d]: %w", where, i, err)
				}
				key = k
			}
			if !known[ref.TargetGVK] {
				return fmt.Errorf("%s: reference %s targets undeclared resource %s", where, key, ref.TargetGVK)
			}
		}
		for _, o := range r.Objects {
			for _, name := range r.variableNames(o) {
				if seenVars[name] {
					return fmt.Errorf("%s: derived variable %s collides with another", where, name)
				}
				seenVars[name] = true
			}
		}
	}
	for _, l := range s.Locals {
		if !localName.MatchString(l.Name) {
			return fmt.Errorf("abstraction %s: local %q must be an identifier", a.Name, l.Name)
		}
		if !types[l.Type] && l.Type != TypeList {
			return fmt.Errorf("abstraction %s: local %s has unknown type %q", a.Name, l.Name, l.Type)
		}
		if seenVars[l.Name] {
			return fmt.Errorf("abstraction %s: local %s collides with a derived variable", a.Name, l.Name)
		}
		for i, v := range l.Values {
			if _, err := (expr.Compiler{}).Compile(expr.Expression(v), nil, l.Type); err != nil {
				return fmt.Errorf("abstraction %s: local %s: value %q is not a %s literal: %v", a.Name, l.Name, v, l.Type, err)
			}
			if slices.Contains(l.Values[:i], v) {
				return fmt.Errorf("abstraction %s: local %s: duplicate value %q", a.Name, l.Name, v)
			}
		}
		seenVars[l.Name] = true
	}
	if s.Bounds.MaxObjectsPerResource < 0 || s.Bounds.MaxInvocations < 0 {
		return fmt.Errorf("abstraction %s: bounds must not be negative", a.Name)
	}
	return nil
}

// mapFields are the object paths whose next element is a map key rather
// than a field name. Under metadata.finalizers the key is a finalizer and
// the field is its membership: a bool that says whether the object carries
// it (ADR-0014). Under status.conditions the key is a condition type and
// the field is a bool: whether the condition's status is True (ADR-0015).
var mapFields = [][]string{{"metadata", "annotations"}, {"metadata", "labels"}, {"metadata", "finalizers"}, {"status", "conditions"}}

// validField checks a field's path, name and predicate and returns its key.
func validField(f Field) (string, error) {
	keyed, err := checkPath(f.Path)
	if err != nil {
		return "", err
	}
	if f.Name != "" && !identifier.MatchString(f.Name) {
		return "", fmt.Errorf("field name %q must be an identifier", f.Name)
	}
	if keyed && f.Name == "" {
		return "", fmt.Errorf("field %s holds a map key and needs a name", strings.Join(f.Path, "."))
	}
	if f.Equals != "" {
		if f.Type != TypeBool {
			return "", fmt.Errorf("field %s: a predicate (equals) has type bool, got %q", f.Key(), f.Type)
		}
		if _, ok := f.Compared(); !ok {
			return "", fmt.Errorf("field %s: equals %s is not a string literal", f.Key(), f.Equals)
		}
	}
	return f.Key(), nil
}

func isMapField(prefix []string) bool {
	for _, m := range mapFields {
		if slices.Equal(prefix, m) {
			return true
		}
	}
	return false
}

// validPath checks an identity or reference path and returns its key.
// These paths derive no variable name, so a map key needs no name.
func validPath(path []string) (string, error) {
	if _, err := checkPath(path); err != nil {
		return "", err
	}
	return PathKey(path), nil
}

// checkPath checks every element of a path and reports whether it holds
// a map key. An error names the element by its index.
func checkPath(path []string) (keyed bool, err error) {
	if len(path) == 0 {
		return false, fmt.Errorf("empty field path")
	}
	for i, p := range path {
		if identifier.MatchString(p) {
			continue
		}
		last := i == len(path)-1
		if _, quoted := MapKey(p); quoted {
			if i == 0 || !last {
				return false, fmt.Errorf("path[%d]: map key %s must be the last element of a path of at least two elements", i, p)
			}
			keyed = true
			continue
		}
		if strings.HasPrefix(p, `"`) {
			return false, fmt.Errorf("path[%d]: map key %s is not a non-empty double-quoted string", i, p)
		}
		if p != "" && i == 2 && last && isMapField(path[:2]) {
			keyed = true
			continue
		}
		return false, fmt.Errorf("path[%d]: element %q must be an identifier; write a map key double-quoted, as '%s' in YAML", i, p, strconv.Quote(p))
	}
	return keyed, nil
}

// MapKey reports whether a path element is a double-quoted map key and
// returns the key it holds.
func MapKey(element string) (string, bool) {
	if len(element) < 2 || element[0] != '"' {
		return "", false
	}
	key, err := strconv.Unquote(element)
	if err != nil || key == "" {
		return "", false
	}
	return key, true
}

// JSONPath returns the object keys a valid path selects: each quoted map
// key is unquoted and every other element is kept. The result is a new
// slice.
func JSONPath(path []string) []string {
	out := make([]string, len(path))
	for i, p := range path {
		if key, ok := MapKey(p); ok {
			p = key
		}
		out[i] = p
	}
	return out
}

// VariableName is the model variable for one field of one object:
// <kind>_<objectID>_<path elements joined by _>.
func VariableName(kind, objectID string, path []string) string {
	return kind + "_" + objectID + "_" + strings.Join(path, "_")
}

// FieldVariable is the model variable for one declared field of one
// object: <kind>_<objectID>_<name> for a named field, otherwise
// VariableName of the field's path.
func FieldVariable(kind, objectID string, f Field) string {
	if f.Name != "" {
		return kind + "_" + objectID + "_" + f.Name
	}
	return VariableName(kind, objectID, f.Path)
}

// ExistsVariable is the model variable saying whether the object exists.
func ExistsVariable(kind, objectID string) string { return kind + "_" + objectID + "_exists" }

func (r Resource) variableNames(o Object) []string {
	out := []string{ExistsVariable(r.GVK.Kind, o.ID)}
	for _, f := range r.Fields {
		out = append(out, FieldVariable(r.GVK.Kind, o.ID, f))
	}
	return out
}

// Initial is the zero value of a model type as a CEL expression.
func Initial(typ string) string {
	switch typ {
	case TypeBool:
		return "false"
	case TypeInt:
		return "0"
	case TypeList:
		return "[]"
	}
	return `""`
}

// StateVariables derives the model state: for every object an exists flag
// and one variable per declared field, plus one variable per local. Names
// are returned in a map; use SortedVariables for a deterministic order.
func (a Abstraction) StateVariables() map[string]model.Variable {
	out := map[string]model.Variable{}
	for _, r := range a.Spec.Resources {
		for _, o := range r.Objects {
			out[ExistsVariable(r.GVK.Kind, o.ID)] = model.Variable{Type: TypeBool, Initial: expr.Expression("false")}
			for _, f := range r.Fields {
				out[FieldVariable(r.GVK.Kind, o.ID, f)] = model.Variable{Type: f.Type, Initial: expr.Expression(Initial(f.Type)), Domain: r.Domain(f)}
			}
		}
	}
	for _, l := range a.Spec.Locals {
		out[l.Name] = model.Variable{Type: l.Type, Initial: expr.Expression(Initial(l.Type))}
	}
	return out
}

// SortedVariables lists the derived variable names in order.
func (a Abstraction) SortedVariables() []string {
	vars := a.StateVariables()
	names := make([]string, 0, len(vars))
	for n := range vars {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// PopulationDomain names the model domain that holds the object IDs of the
// resource of kind: the population a constraint quantifies over with all()
// and exists().
func PopulationDomain(kind string) string { return kind + "_objects" }

// Populations returns one domain per resource, named by PopulationDomain,
// whose values are the IDs of the declared objects in declaration order.
// Generators declare them on the model so constraints can quantify over a
// bounded population.
func (s Spec) Populations() map[string][]string {
	out := map[string][]string{}
	for _, r := range s.Resources {
		ids := make([]string, 0, len(r.Objects))
		for _, o := range r.Objects {
			ids = append(ids, o.ID)
		}
		out[PopulationDomain(r.GVK.Kind)] = ids
	}
	return out
}

// Domain returns the declared value domain of a string field of r as plain
// values, so a concatenation with the field lowers over them (see
// expr.Symbol). It is nil for a field of another type or without a domain.
func (r Resource) Domain(f Field) []string {
	if f.Type != TypeString {
		return nil
	}
	var out []string
	for _, literal := range r.ValueDomains[f.Key()] {
		v, err := strconv.Unquote(literal)
		if err != nil {
			return nil
		}
		out = append(out, v)
	}
	return out
}

// ChoiceValues lists the values the environment chooses for a local: true
// and false for a bool, the declared values otherwise. It reports false
// when the local is not declared or has no values.
func (a Abstraction) ChoiceValues(name string) ([]string, bool) {
	for _, l := range a.Spec.Locals {
		if l.Name != name {
			continue
		}
		if l.Type == TypeBool && len(l.Values) == 0 {
			return []string{"false", "true"}, true
		}
		return slices.Clone(l.Values), len(l.Values) > 0
	}
	return nil, false
}

// Keyed kinds of a field whose value lives in a list of the object
// (ADR-0017): a finalizer's membership, a condition's status being True,
// and the name of an owner reference.
const (
	KeyedFinalizer = "finalizer"
	KeyedCondition = "condition"
	KeyedOwnerName = "ownerName"
)

// Keyed reports whether the path selects a value of a list and how: the
// kind and the list key (the finalizer, the condition type; empty for the
// owner reference name). Annotations and labels are maps and need no
// special access. Keyed accepts both the declared path and its JSONPath.
func Keyed(path []string) (kind, key string) {
	if len(path) != 3 {
		return "", ""
	}
	last := path[2]
	if k, ok := MapKey(last); ok {
		last = k
	}
	switch {
	case path[0] == "metadata" && path[1] == "finalizers":
		return KeyedFinalizer, last
	case path[0] == "status" && path[1] == "conditions":
		return KeyedCondition, last
	case path[0] == "metadata" && path[1] == "ownerReferences" && last == "name":
		return KeyedOwnerName, ""
	}
	return "", ""
}

// OwnerKind returns the kind of the owner reference the resource declares
// (a reference with owner set), or "" when it declares none.
func (r Resource) OwnerKind() ir.GVK {
	for _, ref := range r.References {
		if ref.Owner {
			return ref.TargetGVK
		}
	}
	return ir.GVK{}
}
