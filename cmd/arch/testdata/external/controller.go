// Package external is a fixture for arch generate: a reconciler that calls
// a cloud service through an interface, declared as an external effect with
// two outcomes (ARCH-13), before it labels its object.
package external

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Cloud provisions infrastructure outside the cluster.
type Cloud interface {
	Ensure(ctx context.Context, name string) error
}

// Reconciler provisions the ConfigMap's infrastructure and labels it.
type Reconciler struct {
	Client client.Client
	Cloud  Cloud
}

func (r *Reconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	cm := &corev1.ConfigMap{}
	if err := r.Client.Get(ctx, req.NamespacedName, cm); err != nil {
		return reconcile.Result{}, err
	}
	if err := r.Cloud.Ensure(ctx, cm.Name); err != nil {
		return reconcile.Result{}, err
	}
	cm.Labels = map[string]string{"provisioned": "true"}
	return reconcile.Result{}, r.Client.Update(ctx, cm)
}
