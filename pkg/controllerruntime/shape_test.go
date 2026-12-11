package controllerruntime_test

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	cr "github.com/phoban01/generative-architecture/pkg/controllerruntime"
	"github.com/phoban01/generative-architecture/pkg/effect"
	"github.com/phoban01/generative-architecture/pkg/summaries"
)

func shapeRegistry(t *testing.T, shapes ...[2]string) *effect.Registry {
	t.Helper()
	var entries []effect.Descriptor
	for _, s := range shapes {
		entries = append(entries, effect.Descriptor{ID: s[0], Resource: effect.Resource{Version: "v1", Kind: "ConfigMap"}, Operation: s[1], Consistency: "direct"})
	}
	registry, err := effect.NewRegistry(entries)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

// A client call names the helper shapes of its resource that cover it as
// candidates, beside its own descriptor or instead of one: the owner read
// covers a get, the patch shapes cover get, patch and status patch, at any
// consistency. A call no descriptor and no shape covers fails closed
// (ADR-0017).
func TestObserverResolvesInnerCallsToShapes(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	obj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "test"}}
	var calls []effect.Call
	hook := func(ctx context.Context, c effect.Call, next func() effect.Result) effect.Result {
		calls = append(calls, c)
		return next()
	}
	registry := shapeRegistry(t, [2]string{"readOwner", summaries.ShapeOwnerRead}, [2]string{"ensurePaused", summaries.ShapePausedCondition}, [2]string{"patchObject", summaries.ShapeMergePatch}, [2]string{"readPlain", "get"})
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(obj).WithStatusSubresource(obj).Build()
	direct := cr.Observer{Scheme: scheme, Registry: registry, Hook: hook}.Client(base, "direct")
	cached := cr.Observer{Scheme: scheme, Registry: registry, Hook: hook}.Client(base, "cached")
	read := &corev1.ConfigMap{}
	if err := direct.Get(ctx, client.ObjectKeyFromObject(obj), read); err != nil {
		t.Fatal(err)
	}
	if err := cached.Get(ctx, client.ObjectKeyFromObject(obj), read); err != nil {
		t.Fatal(err)
	}
	read.Data = map[string]string{"k": "v"}
	if err := direct.Patch(ctx, read, client.MergeFrom(obj)); err != nil {
		t.Fatal(err)
	}
	before := read.DeepCopy()
	read.Data["k2"] = "v2"
	if err := direct.Status().Patch(ctx, read, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
		t.Fatal(err)
	}
	if err := direct.Update(ctx, read); err == nil {
		t.Fatal("an update no shape covers must fail closed")
	}
	ids := func(c effect.Call) []string {
		out := []string{c.Descriptor.ID}
		for _, d := range c.Candidates {
			out = append(out, d.ID)
		}
		return out
	}
	want := [][]string{
		{"readPlain", "readPlain", "readOwner", "ensurePaused", "patchObject"},
		{"readOwner", "readOwner", "ensurePaused", "patchObject"},
		{"ensurePaused", "ensurePaused", "patchObject"},
		{"ensurePaused", "ensurePaused", "patchObject"},
	}
	if len(calls) != len(want) {
		t.Fatalf("observed %d calls, want %d", len(calls), len(want))
	}
	for i, c := range calls {
		got := ids(c)
		if len(got) != len(want[i]) {
			t.Fatalf("call %d resolved to %v, want %v", i, got, want[i])
		}
		for j := range got {
			if got[j] != want[i][j] {
				t.Fatalf("call %d resolved to %v, want %v", i, got, want[i])
			}
		}
	}
	if calls[0].Operation != "get" || calls[2].Operation != "patch" || calls[3].Operation != "status.patch" || calls[3].Options["resourceVersion"] == "" {
		t.Fatalf("inner operations %v %v %v", calls[0], calls[2], calls[3])
	}
	// A single covering shape is no candidate list.
	calls = nil
	single := cr.Observer{Scheme: scheme, Registry: shapeRegistry(t, [2]string{"readOwner", summaries.ShapeOwnerRead}), Hook: hook}.Client(base, "direct")
	if err := single.Get(ctx, client.ObjectKeyFromObject(obj), read); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].Descriptor.ID != "readOwner" || calls[0].Candidates != nil {
		t.Fatalf("got %+v", calls)
	}
}

func shapeCall(op, ns, name, rv string) effect.Call {
	opts := map[string]string{}
	if rv != "" {
		opts["resourceVersion"] = rv
	}
	return effect.Call{Descriptor: effect.Descriptor{ID: "x", Resource: effect.Resource{Version: "v1", Kind: "ConfigMap"}}, Key: effect.Key{Namespace: ns, Name: name}, Options: opts, Operation: op, Candidates: []effect.Descriptor{{ID: "x"}}}
}

// The invocation of the patch helper is a get and a locked status patch
// for the conditions, repeated on a conflict, then a patch of the object,
// then a status patch; a call out of that order, on another object or
// unable to complete one of the invocation's effects starts the next
// effect (ADR-0017).
func TestShapeInvocationAcceptsTheHelperOrder(t *testing.T) {
	inv := cr.NewShapeInvocation(summaries.ShapePausedCondition, []string{"x"}, shapeCall("get", "test", "a", ""))
	conflict := apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, "a", errors.New("modified"))
	steps := []struct {
		call effect.Call
		want bool
	}{
		{shapeCall("status.patch", "test", "a", "1"), true}, // the fake answers with a conflict, recorded below
		{shapeCall("get", "test", "a", ""), true},           // the retry after the conflict
		{shapeCall("status.patch", "test", "a", "2"), true},
		{shapeCall("patch", "test", "a", ""), true},
		{shapeCall("status.patch", "test", "a", ""), true},
		{shapeCall("status.patch", "test", "a", ""), false}, // a second status patch is the next effect
	}
	for i, s := range steps {
		if i == 1 {
			inv.Record(effect.Result{Err: conflict})
		} else {
			inv.Record(effect.Result{})
		}
		if got := inv.Accept(s.call); got != s.want {
			t.Fatalf("step %d: accept %v, want %v", i, got, s.want)
		}
	}
	inv = cr.NewShapeInvocation(summaries.ShapeMergePatch, []string{"x"}, shapeCall("patch", "test", "a", ""))
	if inv.Accept(shapeCall("get", "test", "a", "")) {
		t.Fatal("a get after a successful patch is the next effect")
	}
	if inv.Accept(shapeCall("patch", "test", "b", "")) {
		t.Fatal("a call on another object must start the next effect")
	}
	own := shapeCall("status.patch", "test", "a", "")
	own.Descriptor.ID, own.Candidates = "y", nil
	if inv.Accept(own) {
		t.Fatal("a call that completes none of the invocation's effects must start the next effect")
	}
	if !inv.Accept(shapeCall("status.patch", "test", "a", "")) {
		t.Fatal("the status patch follows the object patch")
	}
	owner := cr.NewShapeInvocation(summaries.ShapeOwnerRead, []string{"x"}, shapeCall("get", "test", "a", ""))
	if owner.Accept(shapeCall("get", "test", "a", "")) {
		t.Fatal("an owner read is one get")
	}
}

// The calls of one invocation classify together: any not-found error wins,
// then the first error of a write; a conflict is the helper's retry, and a
// failed get counts only when the helper gave up on it. An injected error
// goes where the helper fails: a write, or the get of an owner read.
func TestShapeInvocationAggregatesResults(t *testing.T) {
	gr := schema.GroupResource{Resource: "configmaps"}
	conflict := apierrors.NewConflict(gr, "a", errors.New("modified"))
	notFound := apierrors.NewNotFound(gr, "a")
	boom := errors.New("boom")
	type step struct {
		op, rv string
		err    error
	}
	for name, tc := range map[string]struct {
		steps []step
		want  error
	}{
		"success":             {[]step{{"get", "", nil}, {"status.patch", "1", nil}, {"patch", "", nil}}, nil},
		"conflict retried":    {[]step{{"get", "", nil}, {"status.patch", "1", conflict}, {"get", "", nil}, {"status.patch", "2", nil}}, nil},
		"get retried":         {[]step{{"get", "", boom}, {"get", "", nil}, {"status.patch", "1", nil}}, nil},
		"get given up":        {[]step{{"get", "", boom}, {"get", "", boom}}, boom},
		"not found wins":      {[]step{{"get", "", notFound}}, notFound},
		"write error":         {[]step{{"get", "", nil}, {"status.patch", "1", boom}}, boom},
		"conflict then error": {[]step{{"get", "", nil}, {"status.patch", "1", conflict}, {"get", "", nil}, {"status.patch", "2", boom}}, boom},
	} {
		var inv *cr.ShapeInvocation
		for i, s := range tc.steps {
			call := shapeCall(s.op, "test", "a", s.rv)
			if i == 0 {
				inv = cr.NewShapeInvocation(summaries.ShapeMergePatch, []string{"x"}, call)
			} else if !inv.Accept(call) {
				t.Fatalf("%s: step %d refused", name, i)
			}
			inv.Record(effect.Result{Err: s.err})
		}
		if got := inv.Err(); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
	patch := cr.NewShapeInvocation(summaries.ShapeMergePatch, []string{"x"}, shapeCall("get", "test", "a", ""))
	owner := cr.NewShapeInvocation(summaries.ShapeOwnerRead, []string{"x"}, shapeCall("get", "test", "a", ""))
	if patch.Injectable(shapeCall("get", "test", "a", "")) || !patch.Injectable(shapeCall("status.patch", "test", "a", "1")) || !owner.Injectable(shapeCall("get", "test", "a", "")) {
		t.Fatal("injectable calls")
	}
}

// The two patch shapes are one group: their invocations look the same.
func TestShapeGroup(t *testing.T) {
	if cr.ShapeGroup(summaries.ShapePausedCondition) != cr.ShapeGroup(summaries.ShapeMergePatch) || cr.ShapeGroup(summaries.ShapeOwnerRead) == cr.ShapeGroup(summaries.ShapeMergePatch) || cr.ShapeGroup("") != "" {
		t.Fatal("shape groups")
	}
}
