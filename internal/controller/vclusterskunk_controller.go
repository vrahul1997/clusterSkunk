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
	"time"

	"k8s.io/apimachinery/pkg/runtime"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	platformv1alpha1 "github.com/vrahul1997/clusterskunk/api/v1alpha1"
	"github.com/vrahul1997/clusterskunk/internal/naming"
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
// +kubebuilder:rbac:groups="",resources=persistentvolumes,verbs=get;list;watch;update;patch;delete
// +kubebuilder:rbac:groups=snapshot.storage.k8s.io,resources=volumesnapshotclasses,verbs=get;list
// +kubebuilder:rbac:groups=snapshot.storage.k8s.io,resources=volumesnapshotcontents,verbs=get;list;create;update;patch;delete
// +kubebuilder:rbac:groups=snapshot.storage.k8s.io,resources=volumesnapshots,verbs=get;list;create;update;patch;delete
// +kubebuilder:rbac:groups=apps,resources=deployments;statefulsets;replicasets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=roles;rolebindings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterroles,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterrolebindings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=batch,resources=jobs;cronjobs,verbs=get;list;watch;create;update;patch;delete

func (r *VClusterSkunkReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var resource platformv1alpha1.VClusterSkunk
	if err := r.Get(ctx, req.NamespacedName, &resource); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	baseLog := log.FromContext(ctx).WithValues(
		"controller", "vclusterskunk",
		"cr", req.String(),
	)

	if err := naming.ValidateCRName(resource.Name); err != nil {
		baseLog.Error(err, "invalid resource")
		return ctrl.Result{}, nil
	}

	releaseName := naming.ReleaseName(resource.Name)
	nsName := naming.TargetNamespace(resource.Name)

	l := baseLog.WithValues(
		"crName", resource.Name,
		"release", releaseName,
		"ns", nsName,
		"ttlMin", resource.Spec.TTLMinutes,
	)

	start := time.Now()
	l.Info("reconcile", "phase", "start")
	defer func() {
		l.Info("reconcile", "phase", "end", "took", time.Since(start).String())
	}()

	if !resource.DeletionTimestamp.IsZero() {
		l.Info("reconcile", "phase", "delete", "action", "delegate")
		return r.handleDelete(ctx, &resource, releaseName, nsName, req.NamespacedName, l)
	}

	added, err := r.ensureFinalizer(ctx, req.NamespacedName, resource.Finalizers)
	if err != nil {
		l.Error(err, "failed to add finalizer")
		return ctrl.Result{}, err
	}
	if added {
		l.Info("reconcile", "phase", "finalizer", "action", "add")
		return ctrl.Result{Requeue: true}, nil
	}

	return r.reconcileActive(ctx, req.NamespacedName, &resource, releaseName, nsName, l)
}

// SetupWithManager sets up the controller with the Manager.
func (r *VClusterSkunkReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&platformv1alpha1.VClusterSkunk{}).
		Named("vclusterskunk").
		Complete(r)
}
