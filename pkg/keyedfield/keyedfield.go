// Package keyedfield reads and writes the abstraction's keyed fields in the
// unstructured content of an object (ADR-0017): a finalizer's membership,
// a condition's status and the name of an owner reference. The generated
// projection, fixtures and environment of a replay use it, so it imports
// no model state.
package keyedfield

// Finalizer reports whether metadata.finalizers holds name.
func Finalizer(obj map[string]any, name string) bool {
	for _, f := range list(obj, "metadata", "finalizers") {
		if f == name {
			return true
		}
	}
	return false
}

// SetFinalizer adds name to metadata.finalizers or removes it.
func SetFinalizer(obj map[string]any, name string, present bool) {
	var out []any
	for _, f := range list(obj, "metadata", "finalizers") {
		if f != name {
			out = append(out, f)
		}
	}
	if present {
		out = append(out, name)
	}
	setList(obj, out, "metadata", "finalizers")
}

// Condition reports whether the status.conditions entry of type typ has
// status True.
func Condition(obj map[string]any, typ string) bool {
	for _, c := range entries(obj, "status", "conditions") {
		if c["type"] == typ {
			return c["status"] == "True"
		}
	}
	return false
}

// SetCondition sets the status of the status.conditions entry of type typ
// to True or False, keeping the entry's other fields, and adds the entry
// when the object has none of that type.
func SetCondition(obj map[string]any, typ string, status bool) {
	value := "False"
	if status {
		value = "True"
	}
	var out []any
	found := false
	for _, c := range entries(obj, "status", "conditions") {
		if c["type"] == typ {
			c["status"] = value
			found = true
		}
		out = append(out, c)
	}
	if !found {
		out = append(out, map[string]any{"type": typ, "status": value})
	}
	setList(obj, out, "status", "conditions")
}

// OwnerName returns the name of the metadata.ownerReferences entry of kind
// (the only entry when kind is empty), or "" when there is none.
func OwnerName(obj map[string]any, kind string) string {
	for _, ref := range entries(obj, "metadata", "ownerReferences") {
		if kind == "" || ref["kind"] == kind {
			name, _ := ref["name"].(string)
			return name
		}
	}
	return ""
}

// SetOwnerName names the metadata.ownerReferences entry of kind, adding
// one of apiVersion and kind when the object has none; an empty name
// removes the entry.
func SetOwnerName(obj map[string]any, apiVersion, kind, name string) {
	var out []any
	found := false
	for _, ref := range entries(obj, "metadata", "ownerReferences") {
		if kind != "" && ref["kind"] != kind {
			out = append(out, ref)
			continue
		}
		if name == "" || found {
			continue
		}
		ref["name"] = name
		found = true
		out = append(out, ref)
	}
	if name != "" && !found {
		out = append(out, map[string]any{"apiVersion": apiVersion, "kind": kind, "name": name})
	}
	setList(obj, out, "metadata", "ownerReferences")
}

func list(obj map[string]any, path ...string) []any {
	cur := any(obj)
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	l, _ := cur.([]any)
	return l
}

func entries(obj map[string]any, path ...string) []map[string]any {
	var out []map[string]any
	for _, e := range list(obj, path...) {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func setList(obj map[string]any, value []any, path ...string) {
	cur := obj
	for _, p := range path[:len(path)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[p] = next
		}
		cur = next
	}
	if len(value) == 0 {
		delete(cur, path[len(path)-1])
		return
	}
	cur[path[len(path)-1]] = value
}
