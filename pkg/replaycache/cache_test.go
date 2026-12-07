package replaycache

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	cr "github.com/phoban01/generative-architecture/pkg/controllerruntime"
)

// A delivered object carries the API's resourceVersion, so an update the
// controller makes from the cached copy succeeds against the API; before
// the delivery the cached copy is stale and the update conflicts.
func TestCacheDeliversTheAPIVersion(t *testing.T) {
	ctx := context.Background()
	key := client.ObjectKey{Namespace: "demo", Name: "acme"}
	obj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "acme"}}
	api := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(obj.DeepCopy()).Build()
	cache, err := New(scheme.Scheme, obj.DeepCopy())
	if err != nil {
		t.Fatal(err)
	}
	c := cr.SplitClient(api, cache)
	live := &corev1.ConfigMap{}
	if err := api.Get(ctx, key, live); err != nil {
		t.Fatal(err)
	}
	live.Data = map[string]string{"k": "v"}
	if err := api.Update(ctx, live); err != nil {
		t.Fatal(err)
	}
	stale := &corev1.ConfigMap{}
	if err := c.Get(ctx, key, stale); err != nil {
		t.Fatal(err)
	}
	if err := c.Update(ctx, stale); !apierrors.IsConflict(err) {
		t.Fatalf("an update from the stale cache must conflict, got %v", err)
	}
	if err := api.Get(ctx, key, live); err != nil {
		t.Fatal(err)
	}
	if err := cache.Deliver(live); err != nil {
		t.Fatal(err)
	}
	fresh := &corev1.ConfigMap{}
	if err := c.Get(ctx, key, fresh); err != nil {
		t.Fatal(err)
	}
	if fresh.ResourceVersion != live.ResourceVersion || fresh.Data["k"] != "v" {
		t.Fatalf("delivered %s %v, API holds %s", fresh.ResourceVersion, fresh.Data, live.ResourceVersion)
	}
	if err := c.Update(ctx, fresh); err != nil {
		t.Fatalf("an update from the delivered copy must succeed: %v", err)
	}
	cache.Evict(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}, "demo", "acme")
	if err := c.Get(ctx, key, fresh); !apierrors.IsNotFound(err) {
		t.Fatalf("an evicted object must be absent, got %v", err)
	}
}
