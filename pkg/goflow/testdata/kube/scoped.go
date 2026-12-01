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
