package adaptergen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/phoban01/generative-architecture/pkg/abstraction"
)

// KeyedField says how a field's value lives in a list of the object
// (ADR-0017): Keyed is the abstraction's keyed kind (finalizer, condition
// or ownerName) or empty for a plain nested field; Key the finalizer or
// condition type; OwnerAPIVersion and OwnerKind the owner reference an
// ownerName field names, when the abstraction declares the owner.
type KeyedField struct {
	Keyed, Key, OwnerAPIVersion, OwnerKind string
}

// KeyedOf describes the keyed access of a field of the resource.
func KeyedOf(r abstraction.Resource, path []string) KeyedField {
	kind, key := abstraction.Keyed(path)
	k := KeyedField{Keyed: kind, Key: key}
	if kind == abstraction.KeyedOwnerName {
		if owner := r.OwnerKind(); owner.Kind != "" {
			k.OwnerKind = owner.Kind
			k.OwnerAPIVersion = owner.Version
			if owner.Group != "" {
				k.OwnerAPIVersion = owner.Group + "/" + owner.Version
			}
		}
	}
	return k
}

// goType is the Go type of the field's value.
func (k KeyedField) goType() string {
	if k.Keyed == abstraction.KeyedOwnerName {
		return abstraction.TypeString
	}
	return abstraction.TypeBool
}

// keyedRead renders the expression that reads the field from obj.Object.
func keyedRead(k KeyedField) (string, error) {
	switch k.Keyed {
	case abstraction.KeyedFinalizer:
		return fmt.Sprintf("keyedfield.Finalizer(obj.Object, %s)", strconv.Quote(k.Key)), nil
	case abstraction.KeyedCondition:
		return fmt.Sprintf("keyedfield.Condition(obj.Object, %s)", strconv.Quote(k.Key)), nil
	case abstraction.KeyedOwnerName:
		return fmt.Sprintf("keyedfield.OwnerName(obj.Object, %s)", strconv.Quote(k.OwnerKind)), nil
	}
	return "", fmt.Errorf("unknown keyed field kind %q", k.Keyed)
}

// keyedSet renders the statement that sets the field of obj.Object to the
// Go expression value.
func keyedSet(k KeyedField, value string) (string, error) {
	switch k.Keyed {
	case abstraction.KeyedFinalizer:
		return fmt.Sprintf("keyedfield.SetFinalizer(obj.Object, %s, %s)", strconv.Quote(k.Key), value), nil
	case abstraction.KeyedCondition:
		return fmt.Sprintf("keyedfield.SetCondition(obj.Object, %s, %s)", strconv.Quote(k.Key), value), nil
	case abstraction.KeyedOwnerName:
		return fmt.Sprintf("keyedfield.SetOwnerName(obj.Object, %s, %s, %s)", strconv.Quote(k.OwnerAPIVersion), strconv.Quote(k.OwnerKind), value), nil
	}
	return "", fmt.Errorf("unknown keyed field kind %q", k.Keyed)
}

// keyedCycle renders the statement that moves the field to the value after
// its current one in values, a Go []any literal.
func keyedCycle(k KeyedField, values string) (string, error) {
	read, err := keyedRead(k)
	if err != nil {
		return "", err
	}
	return keyedSet(k, fmt.Sprintf("environmentNext(%s, %s).(%s)", read, values, k.goType()))
}

// anyList renders Go literals as a []any literal.
func anyList(values []string) string {
	return "[]any{" + strings.Join(values, ", ") + "}"
}

// anyKeyed reports whether a projected object reads a keyed field.
func anyKeyed(objects []projectedObject) bool {
	for _, o := range objects {
		for _, f := range o.Fields {
			if f.Keyed.Keyed != "" {
				return true
			}
		}
	}
	return false
}

// envKeyed reports whether an environment event sets a keyed field.
func envKeyed(changes []changedObject, sets []valueChange) bool {
	for _, c := range changes {
		for _, f := range c.Fields {
			if f.Keyed.Keyed != "" {
				return true
			}
		}
	}
	for _, s := range sets {
		if s.Keyed.Keyed != "" {
			return true
		}
	}
	return false
}
