package controller

import (
	"context"
	"slices"

	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/vrahul1997/clusterskunk/api/v1alpha1"
)

func (r *VClusterSkunkReconciler) ensureFinalizer(
	ctx context.Context,
	key client.ObjectKey,
	finalizers []string,
) (bool, error) {
	if containsString(finalizers, vclusterSkunkFinalizer) {
		return false, nil
	}

	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		fresh := &platformv1alpha1.VClusterSkunk{}
		if err := r.Get(ctx, key, fresh); err != nil {
			return err
		}
		if containsString(fresh.Finalizers, vclusterSkunkFinalizer) {
			return nil
		}
		fresh.Finalizers = append(fresh.Finalizers, vclusterSkunkFinalizer)
		return r.Update(ctx, fresh)
	}); err != nil {
		return false, err
	}

	return true, nil
}

func (r *VClusterSkunkReconciler) removeFinalizer(
	ctx context.Context,
	key client.ObjectKey,
) (ctrl.Result, error) {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		fresh := &platformv1alpha1.VClusterSkunk{}
		if err := r.Get(ctx, key, fresh); err != nil {
			return err
		}
		fresh.Finalizers = removeString(fresh.Finalizers, vclusterSkunkFinalizer)
		return r.Update(ctx, fresh)
	})
	if err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

func containsString(list []string, s string) bool {
	return slices.Contains(list, s)
}

func removeString(list []string, s string) []string {
	out := make([]string, 0, len(list))
	for _, item := range list {
		if item != s {
			out = append(out, item)
		}
	}
	return out
}
