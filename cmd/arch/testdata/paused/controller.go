// Package paused is a fixture for arch generate: a reconciler that checks
// the pause state of its cluster through a helper in the shape of Cluster
// API's paused.EnsurePausedCondition (ADR-0015).
package paused

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Reconciler labels a ConfigMap unless its cluster, a Namespace, is paused.
type Reconciler struct {
	Client client.Client
}

// EnsurePaused mirrors the cluster's pause state into the object's Paused
// condition and reports whether the object is paused and whether the
// condition was patched.
func EnsurePaused(ctx context.Context, c client.Client, cluster *corev1.Namespace, obj *corev1.ConfigMap) (bool, bool, error) {
	paused := cluster.Annotations["paused"] == "true"
	if (obj.Annotations["paused"] == "true") == paused {
		return paused, false, nil
	}
	if obj.Annotations == nil {
		obj.Annotations = map[string]string{}
	}
	obj.Annotations["paused"] = map[bool]string{true: "true", false: "false"}[paused]
	if err := c.Patch(ctx, obj, client.Merge); err != nil {
		return paused, false, err
	}
	return paused, true, nil
}

func (r *Reconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	cm := &corev1.ConfigMap{}
	if err := r.Client.Get(ctx, req.NamespacedName, cm); err != nil {
		return reconcile.Result{}, err
	}
	cluster := &corev1.Namespace{}
	if err := r.Client.Get(ctx, client.ObjectKey{Name: "acme"}, cluster); err != nil {
		return reconcile.Result{}, err
	}
	if isPaused, changed, err := EnsurePaused(ctx, r.Client, cluster, cm); err != nil || isPaused || changed {
		return reconcile.Result{}, err
	}
	cm.Labels = map[string]string{"owned": "true"}
	return reconcile.Result{}, r.Client.Update(ctx, cm)
}
