/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/repo"
	"helm.sh/helm/v3/pkg/storage/driver"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/util/retry"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	platformv1alpha1 "github.com/vrahul1997/clusterskunk/api/v1alpha1"
)

// VClusterSkunkReconciler reconciles a VClusterSkunk object
type VClusterSkunkReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

const vclusterSkunkFinalizer = "platform.clusterskunk.io/finalizer"

// +kubebuilder:rbac:groups=platform.clusterskunk.io,resources=vclusterskunks,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=platform.clusterskunk.io,resources=vclusterskunks/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=platform.clusterskunk.io,resources=vclusterskunks/finalizers,verbs=update
//
// vCluster Helm chart will create common core/app/rbac resources in the target namespace.
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;delete
// +kubebuilder:rbac:groups="",resources=serviceaccounts;services;endpoints;configmaps;secrets;pods,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=apps,resources=deployments;statefulsets;replicasets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=roles;rolebindings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=batch,resources=jobs;cronjobs,verbs=get;list;watch;create;update;patch;delete

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
// TODO(user): Modify the Reconcile function to compare the state specified by
// the VClusterSkunk object against the actual cluster state, and then
// perform operations to make the cluster state reflect the state specified by
// the user.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.23.1/pkg/reconcile
func (r *VClusterSkunkReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	// -----------------------------------------------------------------------------
	// RECONCILE ENTRYPOINT
	// Purpose:
	//   - This function is called by controller-runtime whenever the VClusterSkunk CR
	//     is created/updated/deleted (and also periodically when we Requeue).
	//   - Our job is to make the *actual* cluster match the *desired* state described
	//     by the CR spec.
	// Inputs:
	//   - ctx: request-scoped context (logging, deadlines, cancellation)
	//   - req: namespaced name of the CR that triggered this reconcile
	// Returns:
	//   - ctrl.Result: tells the controller whether to requeue (and when)
	//   - error: if non-nil, controller-runtime will retry reconciliation
	// -----------------------------------------------------------------------------
	var vclusterskunk platformv1alpha1.VClusterSkunk
	if err := r.Get(ctx, req.NamespacedName, &vclusterskunk); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// -----------------------------------------------------------------------------
	// LOGGING SETUP
	// Purpose:
	//   - Create a "base" logger with fields that should appear on *every* log line
	//     for this reconcile request.
	// How it works:
	//   - log.FromContext(ctx) gives us the controller-runtime logger for this request.
	//   - WithValues(...) attaches key/value pairs (structured logging).
	//   - Later logs like l.Info(...) will automatically include these fields.
	// -----------------------------------------------------------------------------
	baseLog := log.FromContext(ctx).WithValues(
		"controller", "vclusterskunk",
		"cr", req.NamespacedName.String(),
	)

	// -----------------------------------------------------------------------------
	// DERIVED NAMES (HELM RELEASE + TARGET NAMESPACE)
	// Purpose:
	//   - Helm needs a release name (unique per namespace).
	//   - We also create a dedicated namespace per vCluster so resources are isolated.
	// Design choice:
	//   - Use CR metadata.name as the single source of truth.
	//     Example:
	//       metadata.name = "demo"  -> releaseName="demo", namespace="vcluster-demo"
	// Why:
	//   - Avoid confusing differences between spec.name and metadata.name.
	//   - Makes cleanup deterministic (we always know what to delete).
	// -----------------------------------------------------------------------------
	releaseName := vclusterskunk.Name
	nsName := "vcluster-" + vclusterskunk.Name

	// -----------------------------------------------------------------------------
	// INPUT VALIDATION
	// Purpose:
	//   - Guardrail: if metadata.name is empty/invalid, we cannot safely create
	//     Helm releases or namespaces.
	// Behavior:
	//   - We log the error and stop reconciling (no requeue).
	// -----------------------------------------------------------------------------
	if strings.TrimSpace(releaseName) == "" {
		baseLog.Error(fmt.Errorf("metadata.name is empty"), "invalid resource")
		return ctrl.Result{}, nil
	}

	l := baseLog.WithValues(
		"crName", vclusterskunk.Name,
		"release", releaseName,
		"ns", nsName,
		"ttlMin", vclusterskunk.Spec.TTLMinutes,
	)

	// -----------------------------------------------------------------------------
	// RECONCILE TIMING
	// Purpose:
	//   - Measure and log how long each reconcile took.
	// How:
	//   - Record start time.
	//   - Use `defer` so the "end" log runs automatically when Reconcile returns
	//     (whether success, error, or early return).
	// -----------------------------------------------------------------------------
	start := time.Now()
	l.Info("reconcile", "phase", "start")
	defer func() {
		l.Info("reconcile", "phase", "end", "took", time.Since(start).String())
	}()

	// -----------------------------------------------------------------------------
	// FINALIZER MANAGEMENT (SAFE CLEANUP ON DELETE)
	// What is a finalizer?
	//   - A string stored on the CR metadata.finalizers list.
	//   - If present, Kubernetes will NOT fully delete the CR until the controller
	//     removes that finalizer.
	// Why we need it:
	//   - When a user deletes the CR (or TTL triggers deletion), we must cleanup
	//     child resources first (Helm release + namespace).
	// Behavior in this block:
	//   - If CR is NOT being deleted (DeletionTimestamp is zero), ensure our finalizer
	//     exists.
	//   - We update the CR using a conflict-safe retry pattern.
	// Returns:
	//   - Requeue=true after adding finalizer so we re-enter reconcile with the
	//     updated object.
	// -----------------------------------------------------------------------------
	if vclusterskunk.DeletionTimestamp.IsZero() {
		if !containsString(vclusterskunk.Finalizers, vclusterSkunkFinalizer) {
			l.Info("reconcile", "phase", "finalizer", "action", "add")
			vclusterskunk.Finalizers = append(vclusterskunk.Finalizers, vclusterSkunkFinalizer)
			if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
				fresh := &platformv1alpha1.VClusterSkunk{}
				if gerr := r.Get(ctx, req.NamespacedName, fresh); gerr != nil {
					return gerr
				}
				if containsString(fresh.Finalizers, vclusterSkunkFinalizer) {
					return nil
				}
				fresh.Finalizers = append(fresh.Finalizers, vclusterSkunkFinalizer)
				return r.Update(ctx, fresh)
			}); err != nil {
				l.Error(err, "failed to add finalizer")
				return ctrl.Result{}, err
			}
			// Requeue so we reconcile with the updated object
			return ctrl.Result{Requeue: true}, nil
		}
	}

	// -----------------------------------------------------------------------------
	// DELETE PATH (DeletionTimestamp is set)
	// Trigger:
	//   - User deletes the CR, OR we call r.Delete(...) due to TTL expiry.
	// Goal:
	//   1) Uninstall Helm release (removes most vcluster resources)
	//   2) Delete the dedicated namespace (removes remaining namespaced resources)
	//   3) Remove the finalizer so Kubernetes can complete CR deletion
	// Important:
	//   - We do NOT remove the finalizer until the namespace is fully gone.
	//   - We requeue while waiting for namespace termination.
	// -----------------------------------------------------------------------------
	if !vclusterskunk.DeletionTimestamp.IsZero() {
		l.Info("reconcile", "phase", "delete", "action", "cleanup_start")

		// Safety valve: don't let the CR hang forever if namespace deletion is stuck.
		// (Useful for dev/test clusters; tune/remove for prod.)
		if time.Since(vclusterskunk.DeletionTimestamp.Time) > 2*time.Minute {
			l.Info("reconcile", "phase", "delete", "action", "force_remove_finalizer", "reason", "stuck_namespace_delete")
			err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
				fresh := &platformv1alpha1.VClusterSkunk{}
				if gerr := r.Get(ctx, req.NamespacedName, fresh); gerr != nil {
					return gerr
				}
				fresh.Finalizers = removeString(fresh.Finalizers, vclusterSkunkFinalizer)
				return r.Update(ctx, fresh)
			})
			if err != nil {
				l.Error(err, "failed to force-remove finalizer")
				return ctrl.Result{}, err
			}
			l.Info("reconcile", "phase", "delete", "action", "finalizer_removed", "mode", "forced")
			return ctrl.Result{}, nil
		}

		// Helm uninstall should be retried if it fails (don't swallow the error silently).
		if err := uninstallVCluster(nsName, releaseName); err != nil {
			l.Error(err, "cleanup failed", "phase", "delete", "action", "helm_uninstall", "retry", "true")
			return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
		}

		// Delete the namespace (idempotent) and only remove the finalizer once it's gone.
		l.Info("reconcile", "phase", "delete", "action", "ensure_namespace_deleted")
		ns := &corev1.Namespace{}
		err := r.Get(ctx, client.ObjectKey{Name: nsName}, ns)
		if err != nil {
			if apierrors.IsNotFound(err) {
				l.Info("reconcile", "phase", "delete", "action", "finalize", "reason", "namespace_already_deleted")
				uerr := retry.RetryOnConflict(retry.DefaultRetry, func() error {
					fresh := &platformv1alpha1.VClusterSkunk{}
					if gerr := r.Get(ctx, req.NamespacedName, fresh); gerr != nil {
						return gerr
					}
					fresh.Finalizers = removeString(fresh.Finalizers, vclusterSkunkFinalizer)
					return r.Update(ctx, fresh)
				})
				if uerr != nil {
					l.Error(uerr, "failed to remove finalizer")
					return ctrl.Result{}, uerr
				}
				l.Info("reconcile", "phase", "delete", "action", "finalizer_removed")
				return ctrl.Result{}, nil
			}
			l.Error(err, "failed to get namespace")
			return ctrl.Result{}, err
		}

		// Namespace exists; request deletion if not already terminating.
		if ns.DeletionTimestamp.IsZero() {
			if derr := r.Delete(ctx, ns); derr != nil && !apierrors.IsNotFound(derr) {
				l.Error(derr, "failed to delete namespace")
				return ctrl.Result{}, derr
			}
			l.Info("reconcile", "phase", "delete", "action", "namespace_delete_requested")
		} else {
			l.Info("reconcile", "phase", "delete", "action", "namespace_terminating")
		}

		// Keep finalizer until namespace is fully removed.
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}

	var requeueAfter time.Duration

	// -----------------------------------------------------------------------------
	// TTL EXPIRY (AUTO-DELETE)
	// Purpose:
	//   - If spec.ttlMinutes is set (>0), automatically delete the CR after that
	//     many minutes from creation time.
	// How:
	//   - Compute expireAt = creationTimestamp + ttlMinutes.
	//   - If now > expireAt, call r.Delete(...) on the CR.
	//     This sets DeletionTimestamp and triggers the DELETE PATH above.
	// Result:
	//   - When not expired yet, we schedule a RequeueAfter so we wake up exactly
	//     when the TTL should expire.
	// -----------------------------------------------------------------------------
	if vclusterskunk.Spec.TTLMinutes > 0 && vclusterskunk.DeletionTimestamp.IsZero() {
		expireAt := vclusterskunk.CreationTimestamp.Add(time.Duration(vclusterskunk.Spec.TTLMinutes) * time.Minute)
		if time.Now().After(expireAt) {
			l.Info("reconcile", "phase", "ttl", "action", "expire", "expireAt", expireAt.Format(time.RFC3339))
			if err := r.Delete(ctx, &vclusterskunk); err != nil && !apierrors.IsNotFound(err) {
				l.Error(err, "failed to delete CR on ttl expiry")
				return ctrl.Result{}, err
			}
			// Requeue quickly to handle finalizer cleanup even if delete watch event is delayed.
			return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
		}
		requeueAfter = time.Until(expireAt)
		if requeueAfter < 0 {
			requeueAfter = 0
		}
		l.Info("reconcile", "phase", "ttl", "action", "schedule", "expireAt", expireAt.Format(time.RFC3339), "requeueAfter", requeueAfter.String())
	}

	// -----------------------------------------------------------------------------
	// ENSURE TARGET NAMESPACE EXISTS
	// Purpose:
	//   - We create a dedicated namespace per vCluster so its resources are isolated
	//     from other vClusters and from the operator namespace.
	// Idempotency:
	//   - Create(...) will fail with AlreadyExists if it is already there.
	//   - We treat AlreadyExists as success.
	// -----------------------------------------------------------------------------
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}}
	l.Info("reconcile", "phase", "ensure", "action", "namespace")
	if err := r.Create(ctx, ns); err != nil && !apierrors.IsAlreadyExists(err) {
		l.Error(err, "failed to create namespace")
		return ctrl.Result{}, err
	}

	// -----------------------------------------------------------------------------
	// ENSURE vCLUSTER IS INSTALLED (HELM APPLY)
	// Purpose:
	//   - Install vCluster chart if not present.
	//   - Upgrade vCluster chart if it already exists.
	// How:
	//   - We use Helm's Go SDK (action package) to run an "upgrade --install" flow.
	// Returns:
	//   - On error, return error so controller-runtime retries.
	// -----------------------------------------------------------------------------
	l.Info("reconcile", "phase", "ensure", "action", "helm_apply")
	if err := installOrUpgradeVCluster(nsName, releaseName, ""); err != nil {
		l.Error(err, "helm install/upgrade failed")
		return ctrl.Result{}, err
	}

	if requeueAfter > 0 {
		l.Info("reconcile", "phase", "end", "action", "requeue", "after", requeueAfter.String())
		return ctrl.Result{RequeueAfter: requeueAfter}, nil
	}
	l.Info("reconcile", "phase", "end", "action", "done")
	return ctrl.Result{}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *VClusterSkunkReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&platformv1alpha1.VClusterSkunk{}).
		Named("vclusterskunk").
		Complete(r)
}

// -----------------------------------------------------------------------------
// installOrUpgradeVCluster
// Purpose:
//   - Idempotently ensure the vCluster Helm chart is installed in `namespace`.
//   - If the release already exists, attempt to upgrade it.
//
// Inputs:
//   - namespace: Kubernetes namespace where vCluster should be installed
//   - releaseName: Helm release name (used to track versions/state)
//   - chartVersion: optional specific chart version ("" means latest allowed by Helm)
//
// Returns:
//   - nil on success
//   - error on failure (caller can requeue/retry)
//
// Notes:
//   - This uses the official Helm v3 Go SDK (helm.sh/helm/v3).
//
// -----------------------------------------------------------------------------
func installOrUpgradeVCluster(namespace, releaseName, chartVersion string) error {
	const repoURL = "https://charts.loft.sh"
	const chartName = "vcluster"

	// Step 1: Build Kubernetes REST config/flags for Helm.
	// - genericclioptions.NewConfigFlags(false) reads kubeconfig/in-cluster config.
	// - Helm uses this to talk to the Kubernetes API.
	flags := genericclioptions.NewConfigFlags(false)

	// Step 2: Initialize Helm action configuration.
	// - action.Configuration holds Kubernetes client, storage driver, and namespace.
	// - Init(...) wires Helm to the target cluster/namespace.
	actionConfig := new(action.Configuration)
	if err := actionConfig.Init(flags, namespace, os.Getenv("HELM_DRIVER"), func(string, ...interface{}) {}); err != nil {
		return fmt.Errorf("helm init: %w", err)
	}

	// Step 3: Helm CLI settings (repo config/cache locations).
	// - We keep these in /tmp so the operator can run without needing user home dir.
	settings := cli.New()
	settings.RepositoryConfig = filepath.Join(os.TempDir(), "helm-repositories.yaml")
	settings.RepositoryCache = filepath.Join(os.TempDir(), "helm-cache")

	// Step 4: Resolve the chart URL from the Helm repository.
	// - This looks up "vcluster" in https://charts.loft.sh (optionally pinned version).
	chartURL, err := repo.FindChartInRepoURL(
		repoURL, chartName, chartVersion,
		"", "", "", getter.All(settings),
	)
	if err != nil {
		return fmt.Errorf("find chart: %w", err)
	}

	// Step 5: Download / locate the chart locally.
	// - LocateChart(...) fetches the chart archive if needed and returns a local path.
	cp := action.ChartPathOptions{}
	cp.Version = chartVersion
	chartPath, err := cp.LocateChart(chartURL, settings)
	if err != nil {
		return fmt.Errorf("locate chart: %w", err)
	}

	// Step 6: Load the chart into memory so Helm can render/apply it.
	ch, err := loader.Load(chartPath)
	if err != nil {
		return fmt.Errorf("load chart: %w", err)
	}

	// Step 7: Chart values.
	// - Empty map means "use chart defaults".
	// - Future: populate this from vclusterskunk.Spec (resources, ingress, sync, etc.).
	values := map[string]interface{}{}

	// Step 8: Upgrade --install flow.
	// - NewUpgrade + Install=true behaves like: helm upgrade --install
	// - If release doesn't exist, Helm installs it.
	// - If it exists, Helm upgrades it.
	up := action.NewUpgrade(actionConfig)
	up.Namespace = namespace
	up.Install = true
	if chartVersion != "" {
		up.Version = chartVersion
	}

	// Step 9: Execute Helm apply.
	// - On certain "no deployed releases" states, we fall back to Install with Replace=true.
	if _, err := up.Run(releaseName, ch, values); err != nil {
		// Helm returns this when a release record exists but there is no deployed revision
		// (e.g., previous install failed). In that case, do an install with Replace=true.
		if errors.Is(err, driver.ErrReleaseNotFound) || strings.Contains(err.Error(), "has no deployed releases") {
			// Fallback: previous release record exists but no successful deployment.
			// - Install with Replace=true overwrites that broken release record.
			ins := action.NewInstall(actionConfig)
			ins.Namespace = namespace
			ins.ReleaseName = releaseName
			ins.Replace = true
			if chartVersion != "" {
				ins.Version = chartVersion
			}
			if _, ierr := ins.Run(ch, values); ierr != nil {
				return fmt.Errorf("install vcluster (replace): %w", ierr)
			}
			return nil
		}
		return fmt.Errorf("install/upgrade vcluster: %w", err)
	}

	return nil
}

// -----------------------------------------------------------------------------
// uninstallVCluster
// Purpose:
//   - Remove the Helm release for vCluster from the given namespace.
//
// Inputs:
//   - namespace: namespace where the Helm release was installed
//   - releaseName: Helm release name
//
// Returns:
//   - nil if uninstall succeeded OR if the release was already gone
//   - error for other failures
//
// Notes:
//   - This is used during the DELETE PATH (finalizer cleanup).
//
// -----------------------------------------------------------------------------
func uninstallVCluster(namespace, releaseName string) error {
	// Step 1: Build Kubernetes REST config/flags for Helm (same as install).
	flags := genericclioptions.NewConfigFlags(false)
	// Step 2: Initialize Helm action configuration for the target namespace.
	actionConfig := new(action.Configuration)
	if err := actionConfig.Init(flags, namespace, os.Getenv("HELM_DRIVER"), func(string, ...interface{}) {}); err != nil {
		return fmt.Errorf("helm init: %w", err)
	}

	// Step 3: Run Helm uninstall.
	// - This removes chart-managed resources and the Helm release record.
	un := action.NewUninstall(actionConfig)
	if _, err := un.Run(releaseName); err != nil {
		// Step 4: Idempotency.
		// - If the release doesn't exist, treat it as success (already cleaned up).
		// Ignore not found / already removed cases
		if errors.Is(err, driver.ErrReleaseNotFound) || strings.Contains(err.Error(), "release: not found") {
			return nil
		}
		return fmt.Errorf("helm uninstall: %w", err)
	}
	return nil
}

func containsString(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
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
