package kube

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Scope bundles the object of a reconcile, as Cluster API scopes do.
type Scope struct {
	CM *corev1.ConfigMap
}

// Scoped reads and writes the ConfigMap through the scope.
func (r *Reconciler) Scoped(ctx context.Context, s *Scope) (reconcile.Result, error) {
	if s.CM.Name == "" {
		return reconcile.Result{}, nil
	}
	controllerutil.AddFinalizer(s.CM, finalizer)
	return reconcile.Result{}, r.read(ctx, s.CM)
}

// Rebound binds the scope's object to a local of the aliased name.
func (r *Reconciler) Rebound(ctx context.Context, s *Scope) (reconcile.Result, error) {
	cm := s.CM
	return reconcile.Result{}, r.read(ctx, cm)
}

// Renamed binds the scope's object to another name.
func (r *Reconciler) Renamed(ctx context.Context, s *Scope) (reconcile.Result, error) {
	other := s.CM
	return reconcile.Result{}, r.read(ctx, other)
}

// Looped runs a loop the model does not read before its read.
func (r *Reconciler) Looped(ctx context.Context, cm *corev1.ConfigMap) (reconcile.Result, error) {
	for i := 0; i < 2; i++ {
		r.read(ctx, cm)
	}
	return reconcile.Result{}, r.read(ctx, cm)
}
