package kube

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/phoban01/generative-architecture/pkg/goflow/testdata/conditions"
)

const readyCondition = "Ready"

// Conditions reads and writes the Ready condition of the ConfigMap.
func (r *Reconciler) Conditions(ctx context.Context, cm *corev1.ConfigMap) (reconcile.Result, error) {
	if conditions.Get(cm, readyCondition) == nil {
		conditions.MarkUnknown(cm, readyCondition, "Pending", "not yet %s", "read")
	}
	if err := r.read(ctx, cm); err != nil {
		conditions.MarkFalse(cm, readyCondition, "ReadFailed", "Error", "%s", err.Error())
		return reconcile.Result{}, err
	}
	if !conditions.IsTrue(cm, readyCondition) {
		conditions.MarkTrue(cm, readyCondition)
	}
	return reconcile.Result{}, nil
}
