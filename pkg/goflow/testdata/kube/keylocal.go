package kube

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func (r *Reconciler) fetch(ctx context.Context, key types.NamespacedName, obj *corev1.Secret) error {
	return nil
}

// KeyLocal builds the key of a read once and reads with it.
func (r *Reconciler) KeyLocal(ctx context.Context, cm *corev1.ConfigMap) (reconcile.Result, error) {
	ref := types.NamespacedName{Name: "credentials", Namespace: cm.Namespace}
	secret := &corev1.Secret{}
	return reconcile.Result{}, r.fetch(ctx, ref, secret)
}
