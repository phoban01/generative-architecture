// Package listfield is a fixture for arch generate: a reconciler that
// records the secrets of a namespace in a list field of a service account.
package listfield

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/reference"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Reconciler lists the secrets and writes their references to the account.
type Reconciler struct {
	Client client.Client
	Scheme *runtime.Scheme
	Target client.ObjectKey
}

func (r *Reconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	secrets := &corev1.SecretList{}
	if err := r.Client.List(ctx, secrets, client.InNamespace(req.Namespace)); err != nil {
		return reconcile.Result{}, err
	}
	account := &corev1.ServiceAccount{}
	if err := r.Client.Get(ctx, r.Target, account); err != nil {
		return reconcile.Result{}, err
	}
	account.Secrets = nil
	for _, s := range secrets.Items {
		ref, err := reference.GetReference(r.Scheme, &s)
		if err != nil {
			continue
		}
		account.Secrets = append(account.Secrets, *ref)
	}
	return reconcile.Result{}, r.Client.Update(ctx, account)
}
