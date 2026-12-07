// Package replaycache holds the informer cache of a replay. It imports no
// model state, so a generated adapter package may import it.
package replaycache

import (
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// Cache is the informer cache of a replay: a client whose objects change
// only when the environment delivers the API's state of one object. A
// delivered object keeps the resourceVersion the API gave it, as an
// informer's does, so a write the controller makes from a cached read
// carries the version the API knows and conflicts only when the API
// moved on since the delivery. A fake client cannot set a version on
// update, so each delivery rebuilds the client from the cache's objects.
type Cache struct {
	client.Client
	scheme  *runtime.Scheme
	objects map[cacheKey]client.Object
}

type cacheKey struct {
	gvk       schema.GroupVersionKind
	namespace string
	name      string
}

// New returns a cache that holds objects. Each object needs a kind
// the scheme knows or an explicit GVK.
func New(scheme *runtime.Scheme, objects ...client.Object) (*Cache, error) {
	c := &Cache{scheme: scheme, objects: map[cacheKey]client.Object{}}
	for _, obj := range objects {
		key, err := c.keyOf(obj)
		if err != nil {
			return nil, err
		}
		c.objects[key] = obj.DeepCopyObject().(client.Object)
	}
	c.rebuild()
	return c, nil
}

// Deliver replaces the cache's copy of live with live, as the API holds
// it, version included; a kind the cache did not hold is added.
func (c *Cache) Deliver(live client.Object) error {
	key, err := c.keyOf(live)
	if err != nil {
		return err
	}
	c.objects[key] = live.DeepCopyObject().(client.Object)
	c.rebuild()
	return nil
}

// Evict removes the cache's copy of the object the API no longer holds.
func (c *Cache) Evict(gvk schema.GroupVersionKind, namespace, name string) {
	delete(c.objects, cacheKey{gvk: gvk, namespace: namespace, name: name})
	c.rebuild()
}

func (c *Cache) keyOf(obj client.Object) (cacheKey, error) {
	gvk, err := gvkFor(c.scheme, obj)
	if err != nil {
		return cacheKey{}, fmt.Errorf("cache object: %w", err)
	}
	return cacheKey{gvk: gvk, namespace: obj.GetNamespace(), name: obj.GetName()}, nil
}

func (c *Cache) rebuild() {
	objects := make([]client.Object, 0, len(c.objects))
	for _, obj := range c.objects {
		objects = append(objects, obj.DeepCopyObject().(client.Object))
	}
	c.Client = fake.NewClientBuilder().WithScheme(c.scheme).WithObjects(objects...).Build()
}

// gvkFor resolves an object's kind: an unstructured object carries its
// own, a typed object needs the scheme.
func gvkFor(scheme *runtime.Scheme, obj client.Object) (schema.GroupVersionKind, error) {
	if u, ok := obj.(*unstructured.Unstructured); ok {
		gvk := u.GroupVersionKind()
		if gvk.Version == "" || gvk.Kind == "" {
			return gvk, fmt.Errorf("unstructured object without a kind")
		}
		return gvk, nil
	}
	return apiutil.GVKForObject(obj, scheme)
}
