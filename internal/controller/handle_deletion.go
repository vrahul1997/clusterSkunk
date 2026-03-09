package controller

import (
	"context"
	"strconv"
	"strings"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/vrahul1997/clusterskunk/api/v1alpha1"
	"github.com/vrahul1997/clusterskunk/internal/helmx"
)

// This handles the deletion of resources
func (r *VClusterSkunkReconciler) handleDelete(
	ctx context.Context,
	resource *platformv1alpha1.VClusterSkunk,
	releaseName string,
	nsName string,
	key client.ObjectKey,
	l logr.Logger,
) (ctrl.Result, error) {
	if err := r.updatePhaseStatus(
		ctx,
		key,
		resource,
		platformv1alpha1.PhaseDeleting,
		"Cleaning up vCluster + namespace",
		releaseName,
		nsName,
		resource.Status.ExpireAt,
	); err != nil {
		return ctrl.Result{}, err
	}

	r.uninstallVClusterAddonsBestEffort(ctx, nsName, releaseName, l)

	report, err := r.cleanupNamespacePVs(ctx, nsName)
	if err != nil {
		return ctrl.Result{}, err
	}
	if report.Observed > 0 || report.PatchedToDelete > 0 || report.DeleteRequested > 0 {
		l.Info(
			"reconcile",
			"phase", "delete",
			"action", "pv_cleanup",
			"observed", report.Observed,
			"patchedToDelete", report.PatchedToDelete,
			"deleteRequested", report.DeleteRequested,
			"remaining", report.RemainingCount(),
			"ns", nsName,
		)
	}

	if err := helmx.UninstallVCluster(nsName, releaseName); err != nil {
		return ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
	}

	ns := &corev1.Namespace{}
	err = r.Get(ctx, client.ObjectKey{Name: nsName}, ns)
	if err != nil {
		if apierrors.IsNotFound(err) {
			postReport, guardErr := r.cleanupNamespacePVs(ctx, nsName)
			if guardErr != nil {
				return ctrl.Result{}, guardErr
			}
			if postReport.Observed > 0 || postReport.PatchedToDelete > 0 || postReport.DeleteRequested > 0 {
				l.Info(
					"reconcile",
					"phase", "delete",
					"action", "pv_cleanup_post_ns_delete",
					"observed", postReport.Observed,
					"patchedToDelete", postReport.PatchedToDelete,
					"deleteRequested", postReport.DeleteRequested,
					"remaining", postReport.RemainingCount(),
					"ns", nsName,
				)
			}

			if postReport.RemainingCount() > 0 && !resource.Spec.AllowFinalizerRemovalWithOrphanedPVs {
				summary := summarizePVNames(postReport.Remaining, 5)
				if serr := r.updatePhaseStatus(
					ctx,
					key,
					resource,
					platformv1alpha1.PhaseDeleting,
					"Waiting for persistent volumes to clean up: "+summary+
						". Set spec.allowFinalizerRemovalWithOrphanedPVs=true only after manual storage verification.",
					releaseName,
					nsName,
					resource.Status.ExpireAt,
				); serr != nil {
					l.Error(serr, "status update failed", "phase", "deleting")
				}
				l.Info("reconcile", "phase", "delete", "action", "wait_pv_cleanup_ack", "remaining", postReport.RemainingCount(), "ns", nsName, "pvs", summary)
				return ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
			}

			if postReport.RemainingCount() > 0 && resource.Spec.AllowFinalizerRemovalWithOrphanedPVs {
				summary := summarizePVNames(postReport.Remaining, 5)
				l.Info("reconcile", "phase", "delete", "action", "ack_orphaned_pvs_bypass", "remaining", postReport.RemainingCount(), "ns", nsName, "pvs", summary)
			}

			return r.removeFinalizer(ctx, key)
		}
		return ctrl.Result{}, err
	}

	if ns.DeletionTimestamp.IsZero() {
		if derr := r.Delete(ctx, ns); derr != nil && !apierrors.IsNotFound(derr) {
			return ctrl.Result{}, derr
		}
	}

	return ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
}

func summarizePVNames(names []string, max int) string {
	if len(names) == 0 {
		return ""
	}
	if max <= 0 || len(names) <= max {
		return strings.Join(names, ",")
	}
	return strings.Join(names[:max], ",") + ",+" + strconv.Itoa(len(names)-max) + " more"
}
