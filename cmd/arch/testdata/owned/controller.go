// Package owned is a fixture for arch generate: a reconciler that reads the
// owner of the object it reconciles through a helper in the shape of
// cluster-api's util.GetOwnerCluster (ADR-0015).
package owned

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Reconciler marks the Namespace that owns a ConfigMap.
type Reconciler struct {
	Client client.Client
}

// GetOwnerNamespace returns the Namespace named by the owner reference of
// kind Namespace, or nil when there is none.
func GetOwnerNamespace(ctx context.Context, c client.Client, obj metav1.ObjectMeta) (*corev1.Namespace, error) {
	for _, ref := range obj.GetOwnerReferences() {
		if ref.Kind != "Namespace" {
			continue
		}
		ns := &corev1.Namespace{}
		if err := c.Get(ctx, client.ObjectKey{Name: ref.Name}, ns); err != nil {
			return nil, err
		}
		return ns, nil
	}
	return nil, nil
}

func (r *Reconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	cm := &corev1.ConfigMap{}
	if err := r.Client.Get(ctx, req.NamespacedName, cm); err != nil {
		return reconcile.Result{}, err
	}
	owner, err := GetOwnerNamespace(ctx, r.Client, cm.ObjectMeta)
	if err != nil {
		return reconcile.Result{}, err
	}
	if owner == nil {
		return reconcile.Result{}, nil
	}
	owner.Labels = map[string]string{"owned": "true"}
	return reconcile.Result{}, r.Client.Update(ctx, owner)
}
