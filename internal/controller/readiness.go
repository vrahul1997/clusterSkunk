package controller

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// isVClusterWorkloadsReady checks whether vCluster workloads in the target namespace
// are actually Ready (pods up), not just "Helm release deployed".
//
// Uses standard Helm chart label:
//
//	app.kubernetes.io/instance = <releaseName>
//
// Ready when:
//   - all Deployments matching the release label have AvailableReplicas == Replicas
//   - all StatefulSets matching the release label have ReadyReplicas == Replicas
//
// Returns:
//
//	ready:  true if workloads are ready
//	reason: short human-readable message for logs/status
func (r *VClusterSkunkReconciler) isVClusterWorkloadsReady(
	ctx context.Context,
	namespace string,
	releaseName string,
) (ready bool, reason string, err error) {
	labels := map[string]string{
		"app.kubernetes.io/instance": releaseName,
	}

	// --- 1) Deployments (label-based) ---
	var depList appsv1.DeploymentList
	if err := r.List(ctx, &depList, client.InNamespace(namespace), client.MatchingLabels(labels)); err != nil {
		return false, "failed to list deployments", err
	}
	for _, d := range depList.Items {
		replicas := int32(1)
		if d.Spec.Replicas != nil {
			replicas = *d.Spec.Replicas
		}
		if d.Status.AvailableReplicas < replicas {
			return false, fmt.Sprintf("deployment %s available %d/%d", d.Name, d.Status.AvailableReplicas, replicas), nil
		}
	}

	// --- 2) StatefulSets (label-based) ---
	var stsList appsv1.StatefulSetList
	if err := r.List(ctx, &stsList, client.InNamespace(namespace), client.MatchingLabels(labels)); err != nil {
		return false, "failed to list statefulsets", err
	}
	for _, s := range stsList.Items {
		replicas := int32(1)
		if s.Spec.Replicas != nil {
			replicas = *s.Spec.Replicas
		}
		if s.Status.ReadyReplicas < replicas {
			return false, fmt.Sprintf("statefulset %s ready %d/%d", s.Name, s.Status.ReadyReplicas, replicas), nil
		}
	}

	// --- 3) Pods (label-based) ---
	// If the chart hasn't created Deployments/StatefulSets yet, check pods.
	// This is still label-based, so it may miss workloads if the chart's labels differ.
	var labeledPods corev1.PodList
	if err := r.List(ctx, &labeledPods, client.InNamespace(namespace), client.MatchingLabels(labels)); err != nil {
		return false, "failed to list pods", err
	}
	if len(depList.Items) == 0 && len(stsList.Items) == 0 {
		if len(labeledPods.Items) == 0 {
			// fall through to the namespace-wide fallback below
		} else {
			for _, p := range labeledPods.Items {
				if p.Status.Phase != corev1.PodRunning {
					return false, fmt.Sprintf("pod %s phase %s", p.Name, p.Status.Phase), nil
				}
				if !podReady(&p) {
					return false, fmt.Sprintf("pod %s not ready", p.Name), nil
				}
			}
			return true, "workloads ready", nil
		}
	}

	// --- 4) Final fallback: check ALL pods in the namespace ---
	// This avoids getting stuck in Installing if the Helm chart labels don't match
	// app.kubernetes.io/instance.
	var allPods corev1.PodList
	if err := r.List(ctx, &allPods, client.InNamespace(namespace)); err != nil {
		return false, "failed to list pods (namespace)", err
	}
	if len(allPods.Items) == 0 {
		return false, "no pods found yet", nil
	}

	// Ignore obvious noise pods if any (optional, very light filtering)
	// We'll treat Succeeded pods as OK (hook jobs).
	for _, p := range allPods.Items {
		if p.Status.Phase == corev1.PodSucceeded {
			continue
		}
		if p.Status.Phase != corev1.PodRunning {
			return false, fmt.Sprintf("pod %s phase %s", p.Name, p.Status.Phase), nil
		}
		if !podReady(&p) {
			return false, fmt.Sprintf("pod %s not ready", p.Name), nil
		}
	}

	return true, "workloads ready", nil
}

func podReady(p *corev1.Pod) bool {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}
