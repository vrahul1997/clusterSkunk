package controller

import (
	"context"
	"sort"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type pvCleanupReport struct {
	Observed        int
	PatchedToDelete int
	DeleteRequested int
	Remaining       []string
}

func (r pvCleanupReport) RemainingCount() int {
	return len(r.Remaining)
}

// cleanupNamespacePVs applies storage guardrails for an ephemeral namespace:
// 1) force matching PV reclaim policy to Delete
// 2) explicitly delete matching PV objects to trigger backend cleanup sooner
//
// Remaining PVs are returned so caller can decide whether to block finalizer
// removal or proceed when explicitly acknowledged by user.
func (r *VClusterSkunkReconciler) cleanupNamespacePVs(
	ctx context.Context,
	namespace string,
) (pvCleanupReport, error) {
	report := pvCleanupReport{}

	pvs, err := r.listNamespaceClaimPVs(ctx, namespace)
	if err != nil {
		return report, err
	}
	report.Observed = len(pvs)

	for _, pv := range pvs {
		if pv.Spec.PersistentVolumeReclaimPolicy == corev1.PersistentVolumeReclaimDelete {
			// no-op
		} else {
			if err := r.forcePVReclaimPolicyDelete(ctx, client.ObjectKey{Name: pv.Name}, namespace); err != nil {
				return report, err
			}
			report.PatchedToDelete++
		}

		deleted, err := r.deletePVIfExists(ctx, client.ObjectKey{Name: pv.Name}, namespace)
		if err != nil {
			return report, err
		}
		if deleted {
			report.DeleteRequested++
		}
	}

	remaining, err := r.listNamespacePVNames(ctx, namespace)
	if err != nil {
		return report, err
	}
	report.Remaining = remaining
	return report, nil
}

func (r *VClusterSkunkReconciler) listNamespaceClaimPVs(
	ctx context.Context,
	namespace string,
) ([]corev1.PersistentVolume, error) {
	var pvList corev1.PersistentVolumeList
	if err := r.List(ctx, &pvList); err != nil {
		return nil, err
	}

	out := make([]corev1.PersistentVolume, 0, len(pvList.Items))
	for _, pv := range pvList.Items {
		if pv.Spec.ClaimRef == nil || pv.Spec.ClaimRef.Namespace != namespace {
			continue
		}
		out = append(out, pv)
	}
	return out, nil
}

func (r *VClusterSkunkReconciler) listNamespacePVNames(
	ctx context.Context,
	namespace string,
) ([]string, error) {
	pvs, err := r.listNamespaceClaimPVs(ctx, namespace)
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(pvs))
	for _, pv := range pvs {
		names = append(names, pv.Name)
	}
	sort.Strings(names)
	return names, nil
}

func (r *VClusterSkunkReconciler) forcePVReclaimPolicyDelete(
	ctx context.Context,
	key client.ObjectKey,
	namespace string,
) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		fresh := &corev1.PersistentVolume{}
		if err := r.Get(ctx, key, fresh); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return err
		}

		if fresh.Spec.ClaimRef == nil || fresh.Spec.ClaimRef.Namespace != namespace {
			return nil
		}
		if fresh.Spec.PersistentVolumeReclaimPolicy == corev1.PersistentVolumeReclaimDelete {
			return nil
		}

		fresh.Spec.PersistentVolumeReclaimPolicy = corev1.PersistentVolumeReclaimDelete
		return r.Update(ctx, fresh)
	})
}

func (r *VClusterSkunkReconciler) deletePVIfExists(
	ctx context.Context,
	key client.ObjectKey,
	namespace string,
) (bool, error) {
	fresh := &corev1.PersistentVolume{}
	if err := r.Get(ctx, key, fresh); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	if fresh.Spec.ClaimRef == nil || fresh.Spec.ClaimRef.Namespace != namespace {
		return false, nil
	}
	if !fresh.DeletionTimestamp.IsZero() {
		return false, nil
	}

	if err := r.Delete(ctx, fresh); err != nil && !apierrors.IsNotFound(err) {
		return false, err
	}

	return true, nil
}
