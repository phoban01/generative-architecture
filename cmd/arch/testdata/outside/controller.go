// Package outside is a fixture for arch generate: a reconciler that builds
// the object it creates with a helper the model does not read, so the
// helper's results are declared outside the model.
package outside

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Reconciler creates the copy a schedule names.
type Reconciler struct {
	Client client.Client
}

func (r *Reconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	source := &corev1.ConfigMap{}
	if err := r.Client.Get(ctx, req.NamespacedName, source); err != nil {
		return reconcile.Result{}, err
	}
	due, err := r.nextRun(source)
	if err != nil {
		return reconcile.Result{}, nil
	}
	if due.IsZero() {
		return reconcile.Result{}, nil
	}
	copy, err := r.build(source, due)
	if err != nil {
		return reconcile.Result{}, nil
	}
	if err := r.Client.Create(ctx, copy); err != nil {
		return reconcile.Result{}, err
	}
	return reconcile.Result{}, nil
}

func (r *Reconciler) nextRun(source *corev1.ConfigMap) (time.Time, error) {
	return time.Now(), nil
}

func (r *Reconciler) build(source *corev1.ConfigMap, due time.Time) (*corev1.ConfigMap, error) {
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: source.Namespace, Name: fmt.Sprintf("copy-%d", due.Unix())}}, nil
}
