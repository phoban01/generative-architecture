package adaptergen_test

import (
	"strings"
	"testing"

	"github.com/phoban01/generative-architecture/pkg/adaptergen"
	"github.com/phoban01/generative-architecture/pkg/adaptergen/internal/fixture"
	"github.com/phoban01/generative-architecture/pkg/ir"
)

// A list(string) field projects as the IDs of the objects its entries name.
func TestGenerateReaderProjectionList(t *testing.T) {
	cronJob := ir.GVK{Group: "batch.tutorial.kubebuilder.io", Version: "v1", Kind: "CronJob"}
	job := ir.GVK{Group: "batch", Version: "v1", Kind: "Job"}
	key := ir.ObjectRef{GVK: cronJob, Namespace: "default", Name: "nightly"}
	ps := []adaptergen.Projection{
		{State: "CronJob_cron_exists", Resource: cronJob, Key: key, Type: "bool"},
		{State: "CronJob_cron_status_active", Resource: cronJob, Key: key, JSONPath: []string{"status", "active"}, Type: "list(string)", Identities: []adaptergen.Identity{
			{Key: ir.ObjectRef{GVK: job, Namespace: "default", Name: "nightly-1767225600"}, ID: "run1"},
			{Key: ir.ObjectRef{GVK: job, Namespace: "default", Name: "nightly-1767225660"}, ID: "run2"},
		}},
	}
	src, err := adaptergen.GenerateReaderProjection(fixture.Package, ps)
	if err != nil {
		t.Fatal(err)
	}
	typecheck(t, src)
	for _, want := range []string{
		`state["CronJob_cron_status_active"] = []any{}`,
		`unstructured.NestedSlice(obj.Object, "status", "active")`,
		`projectIdentities(v, []projectIdentity{{Namespace: "default", Name: "nightly-1767225600", ID: "run1"}, {Namespace: "default", Name: "nightly-1767225660", ID: "run2"}})`,
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("generated source lacks %q", want)
		}
	}
	ps[1].Compare, ps[1].Equals, ps[1].Type = true, "x", "bool"
	ps[1].Type = "list(string)"
	if _, err := adaptergen.GenerateReaderProjection(fixture.Package, ps); err == nil || !strings.Contains(err.Error(), "not a predicate") {
		t.Fatalf("a list predicate was generated: %v", err)
	}
}
