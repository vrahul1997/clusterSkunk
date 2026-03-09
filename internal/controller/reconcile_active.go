package controller

import (
	"context"
	"time"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/vrahul1997/clusterskunk/api/v1alpha1"
	"github.com/vrahul1997/clusterskunk/internal/helmx"
)

const (
	waitRequeueAfter     = 5 * time.Second
	postTTLDeleteRequeue = 2 * time.Second
)

func (r *VClusterSkunkReconciler) reconcileActive(
	ctx context.Context,
	key client.ObjectKey,
	resource *platformv1alpha1.VClusterSkunk,
	releaseName string,
	nsName string,
	l logr.Logger,
) (ctrl.Result, error) {
	r.ensurePendingStatus(ctx, key, resource, releaseName, nsName, l)

	l.Info("reconcile", "section", "ensure", "action", "namespace")
	if err := r.ensureNamespace(ctx, nsName); err != nil {
		l.Error(err, "failed to ensure namespace")
		return ctrl.Result{}, err
	}

	helmReady, result, err := r.ensureHelmReady(ctx, key, resource, releaseName, nsName, l)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !helmReady {
		return result, nil
	}

	expireAt := resource.Status.ExpireAt
	if resource.Status.Phase == platformv1alpha1.PhaseReady {
		expired, result, err := r.expireIfDue(ctx, resource, expireAt, l)
		if err != nil {
			return ctrl.Result{}, err
		}
		if expired {
			return result, nil
		}
	}

	workloadsReady, reason, err := r.isVClusterWorkloadsReady(ctx, nsName, releaseName)
	if err != nil {
		l.Error(err, "workload readiness check failed")
		return ctrl.Result{}, err
	}
	if !workloadsReady {
		if serr := r.updatePhaseStatus(
			ctx,
			key,
			resource,
			platformv1alpha1.PhaseInstalling,
			"Waiting for vCluster pods to be Ready: "+reason,
			releaseName,
			nsName,
			expireAt,
		); serr != nil {
			l.Error(serr, "status update failed", "phase", "installing")
		}
		l.Info("reconcile", "section", "ensure", "action", "workloads_wait", "ready", false, "reason", reason)
		return ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
	}

	addonsReady, addonsResult, err := r.ensureVClusterAddons(ctx, key, resource, releaseName, nsName, expireAt, l)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !addonsReady {
		return addonsResult, nil
	}

	readyExpireAt := startReadyTTL(expireAt, resource.Spec.TTLMinutes, l)
	if err := r.updatePhaseStatus(
		ctx,
		key,
		resource,
		platformv1alpha1.PhaseReady,
		"vCluster deployed with Prometheus operator and baseline network policies",
		releaseName,
		nsName,
		readyExpireAt,
	); err != nil {
		l.Error(err, "status update failed", "phase", "ready")
	}

	return r.requeueForTTL(ctx, resource, readyExpireAt, l)
}

func (r *VClusterSkunkReconciler) ensurePendingStatus(
	ctx context.Context,
	key client.ObjectKey,
	resource *platformv1alpha1.VClusterSkunk,
	releaseName string,
	nsName string,
	l logr.Logger,
) {
	if resource.Status.Phase != "" && resource.Status.ObservedGeneration == resource.Generation {
		return
	}

	if err := r.updatePhaseStatus(
		ctx,
		key,
		resource,
		platformv1alpha1.PhasePending,
		"Reconciling",
		releaseName,
		nsName,
		resource.Status.ExpireAt,
	); err != nil {
		l.Error(err, "status update failed", "phase", "pending")
	}
}

func (r *VClusterSkunkReconciler) ensureHelmReady(
	ctx context.Context,
	key client.ObjectKey,
	resource *platformv1alpha1.VClusterSkunk,
	releaseName string,
	nsName string,
	l logr.Logger,
) (bool, ctrl.Result, error) {
	if !shouldRunHelm(resource) {
		return true, ctrl.Result{}, nil
	}

	l.Info("reconcile", "section", "ensure", "action", "helm_check")
	applied, err := helmx.EnsureVClusterInstalled(nsName, releaseName, "")
	if err != nil {
		l.Error(err, "helm ensure failed")
		return false, ctrl.Result{}, err
	}

	deployed, err := helmx.IsReleaseDeployed(nsName, releaseName)
	if err != nil {
		l.Error(err, "helm status check failed")
		return false, ctrl.Result{}, err
	}

	if applied {
		_ = r.updatePhaseStatus(
			ctx,
			key,
			resource,
			platformv1alpha1.PhaseInstalling,
			"Installing/Upgrading vCluster (Helm apply executed)",
			releaseName,
			nsName,
			resource.Status.ExpireAt,
		)
	}

	if !deployed {
		_ = r.updatePhaseStatus(
			ctx,
			key,
			resource,
			platformv1alpha1.PhaseInstalling,
			"Waiting for Helm release to become Deployed",
			releaseName,
			nsName,
			resource.Status.ExpireAt,
		)
		return false, ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
	}

	return true, ctrl.Result{}, nil
}

func startReadyTTL(expireAt *metav1.Time, ttlMinutes int32, l logr.Logger) *metav1.Time {
	if ttlMinutes <= 0 || expireAt != nil {
		return expireAt
	}

	t := metav1.NewTime(time.Now().Add(time.Duration(ttlMinutes) * time.Minute))
	readyExpireAt := &t
	l.Info("reconcile", "section", "ttl", "action", "start", "expireAt", readyExpireAt.Format(time.RFC3339))

	return readyExpireAt
}

func (r *VClusterSkunkReconciler) requeueForTTL(
	ctx context.Context,
	resource *platformv1alpha1.VClusterSkunk,
	expireAt *metav1.Time,
	l logr.Logger,
) (ctrl.Result, error) {
	if expireAt == nil {
		l.Info("reconcile", "section", "end", "action", "done")
		return ctrl.Result{}, nil
	}

	if time.Now().After(expireAt.Time) {
		l.Info("reconcile", "section", "ttl", "action", "expire", "expireAt", expireAt.Format(time.RFC3339))
		if err := r.Delete(ctx, resource); err != nil && !apierrors.IsNotFound(err) {
			l.Error(err, "failed to delete CR on ttl expiry")
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: postTTLDeleteRequeue}, nil
	}

	requeueAfter := max(time.Until(expireAt.Time), 0)
	l.Info("reconcile", "section", "ttl", "action", "schedule", "expireAt", expireAt.Format(time.RFC3339), "requeueAfter", requeueAfter.String())

	if requeueAfter > 0 {
		l.Info("reconcile", "section", "end", "action", "requeue", "after", requeueAfter.String())
		return ctrl.Result{RequeueAfter: requeueAfter}, nil
	}

	l.Info("reconcile", "section", "end", "action", "done")
	return ctrl.Result{}, nil
}

func (r *VClusterSkunkReconciler) expireIfDue(
	ctx context.Context,
	resource *platformv1alpha1.VClusterSkunk,
	expireAt *metav1.Time,
	l logr.Logger,
) (bool, ctrl.Result, error) {
	if expireAt == nil || time.Now().Before(expireAt.Time) {
		return false, ctrl.Result{}, nil
	}

	l.Info("reconcile", "section", "ttl", "action", "expire", "expireAt", expireAt.Format(time.RFC3339))
	if err := r.Delete(ctx, resource); err != nil && !apierrors.IsNotFound(err) {
		l.Error(err, "failed to delete CR on ttl expiry")
		return false, ctrl.Result{}, err
	}

	return true, ctrl.Result{RequeueAfter: postTTLDeleteRequeue}, nil
}

func shouldRunHelm(resource *platformv1alpha1.VClusterSkunk) bool {
	return resource.Status.ObservedGeneration != resource.Generation ||
		resource.Status.Phase == "" ||
		resource.Status.Phase == platformv1alpha1.PhasePending ||
		resource.Status.Phase == platformv1alpha1.PhaseInstalling
}
