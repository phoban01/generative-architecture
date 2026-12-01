package kube

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/phoban01/generative-architecture/pkg/goflow/testdata/wrappedlog"
)

// Fail returns a new error built by a constructor, wraps the error of a
// summarized read, and joins it with nil.
func (r *Reconciler) Fail(ctx context.Context, cm *corev1.ConfigMap, ready bool) (reconcile.Result, error) {
	err := r.read(ctx, cm)
	if ready {
		return reconcile.Result{}, errors.New("not ready")
	}
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("read %s: %w", cm.Name, err)
	}
	return reconcile.Result{}, errors.Join(nil, err)
}

// JoinOpaque joins an error no summary produced.
func (r *Reconciler) JoinOpaque(ctx context.Context, cm *corev1.ConfigMap) (reconcile.Result, error) {
	return reconcile.Result{}, errors.Join(ctx.Err())
}

// WrappedLog logs through a project logger wrapper, with a klog helper in
// a log value.
func (r *Reconciler) WrappedLog(ctx context.Context, cm *corev1.ConfigMap, ready bool) (reconcile.Result, error) {
	log := wrappedlog.FromContext(ctx)
	log = log.WithValues("configmap", klog.KObj(cm))
	if ready {
		log.Info("ready")
		return reconcile.Result{}, nil
	}
	log.Error(nil, "not ready")
	return reconcile.Result{}, nil
}
