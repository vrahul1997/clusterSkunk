package status

import (
	"context"
	"time"

	platformv1alpha1 "github.com/vrahul1997/clusterskunk/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type Update struct {
	Phase           platformv1alpha1.VClusterSkunkPhase
	Message         string
	ReleaseName     string
	TargetNamespace string
	ExpireAt        *metav1.Time
	ObservedGen     int64
}

func UpdateStatus(ctx context.Context, c client.Client, key client.ObjectKey, u Update) error {
	// Status updates can conflict when multiple reconciles overlap.
	// RetryOnConflict re-fetches and retries the update if the resourceVersion changed.
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		fresh := &platformv1alpha1.VClusterSkunk{}
		if err := c.Get(ctx, key, fresh); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return err
		}

		sameExpireAt := (fresh.Status.ExpireAt == nil && u.ExpireAt == nil) || (fresh.Status.ExpireAt != nil && u.ExpireAt != nil && fresh.Status.ExpireAt.Time.Equal(u.ExpireAt.Time))

		if fresh.Status.Phase == u.Phase &&
			fresh.Status.Message == u.Message &&
			fresh.Status.ReleaseName == u.ReleaseName &&
			fresh.Status.TargetNamespace == u.TargetNamespace &&
			sameExpireAt &&
			fresh.Status.ObservedGeneration == u.ObservedGen {
			return nil
		}

		// Mutate Status
		fresh.Status.Phase = u.Phase
		fresh.Status.Message = u.Message
		fresh.Status.ReleaseName = u.ReleaseName
		fresh.Status.TargetNamespace = u.TargetNamespace
		fresh.Status.ExpireAt = u.ExpireAt
		fresh.Status.ObservedGeneration = u.ObservedGen

		err := c.Status().Update(ctx, fresh)
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	})
}

func ExpireAt(created metav1.Time, ttlMin int32) *metav1.Time {
	if ttlMin <= 0 {
		return nil
	}
	t := metav1.NewTime(created.Add(time.Duration(ttlMin) * time.Minute))
	return &t
}
