package kube

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Tail hands the reconcile to a method of the receiver in its return.
func (r *Reconciler) Tail(ctx context.Context, cm *corev1.ConfigMap, ready bool) (reconcile.Result, error) {
	if ready {
		return r.finish(ctx, cm)
	}
	return r.tail(ctx, cm, ready)
}

func (r *Reconciler) tail(ctx context.Context, obj *corev1.ConfigMap, done bool) (reconcile.Result, error) {
	if done {
		return reconcile.Result{}, nil
	}
	return reconcile.Result{}, r.read(ctx, obj)
}

func (r *Reconciler) finish(ctx context.Context, cm *corev1.ConfigMap) (reconcile.Result, error) {
	return reconcile.Result{}, nil
}

// Recurse calls itself in its return.
func (r *Reconciler) Recurse(ctx context.Context, cm *corev1.ConfigMap) (reconcile.Result, error) {
	return r.Recurse(ctx, cm)
}

// Assigned calls a helper of the receiver in an assignment and branches on
// its results.
func (r *Reconciler) Assigned(ctx context.Context, cm *corev1.ConfigMap) (reconcile.Result, error) {
	n, err := r.count(ctx, cm)
	if err != nil {
		return reconcile.Result{}, err
	}
	if n > 0 {
		return reconcile.Result{}, nil
	}
	return reconcile.Result{}, r.read(ctx, cm)
}

func (r *Reconciler) count(ctx context.Context, obj *corev1.ConfigMap) (int, error) {
	if obj.Name == "" {
		return 0, nil
	}
	return 1, r.read(ctx, obj)
}
