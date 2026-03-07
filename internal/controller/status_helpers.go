package controller

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/vrahul1997/clusterskunk/api/v1alpha1"
	"github.com/vrahul1997/clusterskunk/internal/status"
)

func (r *VClusterSkunkReconciler) updatePhaseStatus(
	ctx context.Context,
	key client.ObjectKey,
	resource *platformv1alpha1.VClusterSkunk,
	phase platformv1alpha1.VClusterSkunkPhase,
	message string,
	releaseName string,
	targetNamespace string,
	expireAt *metav1.Time,
) error {
	return status.UpdateStatus(ctx, r.Client, key, status.Update{
		Phase:           phase,
		Message:         message,
		ReleaseName:     releaseName,
		TargetNamespace: targetNamespace,
		ExpireAt:        expireAt,
		ObservedGen:     resource.Generation,
	})
}
