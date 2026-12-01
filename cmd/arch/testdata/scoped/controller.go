// Package scoped is a fixture for arch generate: a reconciler that holds
// its object in a scope, reads and writes through the scope, and writes the
// object back when the scope closes in a defer, as Cluster API providers do
// (ADR-0015).
package scoped

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Scope bundles the client and the ConfigMap of one reconcile.
type Scope struct {
	Client client.Client
	CM     *corev1.ConfigMap
}

// NewScope builds the scope.
func NewScope(c client.Client, cm *corev1.ConfigMap) (*Scope, error) {
	return &Scope{Client: c, CM: cm}, nil
}

// Close patches the ConfigMap back, as the Cluster API patch helper does.
func (s *Scope) Close(ctx context.Context) error {
	return s.Client.Patch(ctx, s.CM, client.Merge)
}

// Reconciler labels the ConfigMap through a scope.
type Reconciler struct {
	Client client.Client
}

func (r *Reconciler) Reconcile(ctx context.Context, req reconcile.Request) (_ reconcile.Result, reterr error) {
	cm := &corev1.ConfigMap{}
	if err := r.Client.Get(ctx, req.NamespacedName, cm); err != nil {
		return reconcile.Result{}, err
	}
	scope, err := NewScope(r.Client, cm)
	if err != nil {
		return reconcile.Result{}, err
	}
	defer func() {
		if err := scope.Close(ctx); err != nil && reterr == nil {
			reterr = err
		}
	}()
	if scope.CM.Labels["owned"] == "true" {
		return reconcile.Result{}, nil
	}
	scope.CM.Labels = map[string]string{"owned": "true"}
	return reconcile.Result{}, nil
}
