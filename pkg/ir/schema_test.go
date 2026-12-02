package ir

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestSchemaFields pins the field set of the IR schema (docs/ir-schema.md).
// The committed list names every YAML field the current SchemaVersion
// reads, by record type. A removed or renamed field is a schema change and
// needs a new SchemaVersion with a migration; an added field is compatible
// and only needs the list updated. Run with IR_SCHEMA_UPDATE=1 to rewrite
// the list.
func TestSchemaFields(t *testing.T) {
	got := schemaFields()
	path := filepath.Join("testdata", "schema-"+SchemaVersion+".txt")
	if os.Getenv("IR_SCHEMA_UPDATE") != "" {
		if err := os.WriteFile(path, []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with IR_SCHEMA_UPDATE=1 to write the field list", err)
	}
	want := strings.Split(strings.TrimSpace(string(b)), "\n")
	have := map[string]bool{}
	for _, f := range got {
		have[f] = true
	}
	for _, f := range want {
		if !have[f] {
			t.Errorf("field %s is gone from the %s schema; a removed or renamed field needs a new SchemaVersion and a migration in Read", f, SchemaVersion)
		}
	}
	known := map[string]bool{}
	for _, f := range want {
		known[f] = true
	}
	for _, f := range got {
		if !known[f] {
			t.Errorf("field %s is new; add it to %s (IR_SCHEMA_UPDATE=1) and note it in docs/ir-schema.md", f, path)
		}
	}
}

// schemaFields lists Type.field for every YAML field reachable from
// Document, sorted. Types are named once; a field of a nested record type
// names the type it holds so a reader can follow it.
func schemaFields() []string {
	seen := map[reflect.Type]bool{}
	var out []string
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || seen[t] {
			return
		}
		seen[t] = true
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = strings.ToLower(f.Name)
			}
			line := t.Name() + "." + name
			ft := f.Type
			for ft.Kind() == reflect.Pointer || ft.Kind() == reflect.Slice || ft.Kind() == reflect.Map {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				line += " " + ft.Name()
			}
			out = append(out, line)
			walk(f.Type)
		}
	}
	walk(reflect.TypeOf(Document{}))
	sort.Strings(out)
	return out
}
