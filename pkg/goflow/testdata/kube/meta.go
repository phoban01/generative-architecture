package kube

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	kerrors "k8s.io/apimachinery/pkg/util/errors"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const finalizer = "demo.example/finalizer"

// Finalize reads the deletion timestamp and the finalizer, removes the
// finalizer on deletion and adds it otherwise.
func (r *Reconciler) Finalize(ctx context.Context, cm *corev1.ConfigMap) (reconcile.Result, error) {
	if !cm.DeletionTimestamp.IsZero() {
		if !controllerutil.ContainsFinalizer(cm, finalizer) {
			return reconcile.Result{}, nil
		}
		controllerutil.RemoveFinalizer(cm, finalizer)
		return reconcile.Result{}, r.read(ctx, cm)
	}
	if controllerutil.AddFinalizer(cm, finalizer) {
		return reconcile.Result{}, r.read(ctx, cm)
	}
	return reconcile.Result{}, nil
}

// Aggregate collects the errors of two reads and returns them as one.
func (r *Reconciler) Aggregate(ctx context.Context, cm *corev1.ConfigMap) (reconcile.Result, error) {
	allErrs := []error{}
	if err := r.read(ctx, cm); err != nil {
		allErrs = append(allErrs, fmt.Errorf("first: %w", err))
	}
	if err := r.read(ctx, cm); err != nil {
		allErrs = append(allErrs, err)
	}
	if len(allErrs) > 0 {
		return reconcile.Result{}, kerrors.NewAggregate(allErrs)
	}
	return reconcile.Result{}, nil
}
