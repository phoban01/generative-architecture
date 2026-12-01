package kube

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Deferred writes the ConfigMap back at every exit, as a Cluster API scope's
// Close does, and keeps the first error.
func (r *Reconciler) Deferred(ctx context.Context, cm *corev1.ConfigMap) (_ reconcile.Result, reterr error) {
	defer func() {
		if err := r.read(ctx, cm); err != nil && reterr == nil {
			reterr = err
		}
	}()
	if cm.Name == "" {
		return reconcile.Result{}, nil
	}
	return reconcile.Result{}, r.read(ctx, cm)
}

// DeferredCall defers a call that is not a function literal.
func (r *Reconciler) DeferredCall(ctx context.Context, cm *corev1.ConfigMap) (reconcile.Result, error) {
	defer r.read(ctx, cm)
	return reconcile.Result{}, nil
}
