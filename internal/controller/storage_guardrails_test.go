package controller

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

var _ = Describe("Storage Guardrails", func() {
	It("patches retain reclaim policy and deletes PVs tied to the namespace", func() {
		ctx := context.Background()
		targetNS := "vcluster-demo"

		clientBuilder := fake.NewClientBuilder().
			WithScheme(storageGuardrailScheme()).
			WithObjects(
				&corev1.PersistentVolume{
					ObjectMeta: metav1.ObjectMeta{Name: "pv-target-retain"},
					Spec: corev1.PersistentVolumeSpec{
						ClaimRef: &corev1.ObjectReference{
							Namespace: targetNS,
							Name:      "data-a",
						},
						PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimRetain,
					},
				},
				&corev1.PersistentVolume{
					ObjectMeta: metav1.ObjectMeta{Name: "pv-target-delete"},
					Spec: corev1.PersistentVolumeSpec{
						ClaimRef: &corev1.ObjectReference{
							Namespace: targetNS,
							Name:      "data-b",
						},
						PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimDelete,
					},
				},
				&corev1.PersistentVolume{
					ObjectMeta: metav1.ObjectMeta{Name: "pv-other-retain"},
					Spec: corev1.PersistentVolumeSpec{
						ClaimRef: &corev1.ObjectReference{
							Namespace: "other",
							Name:      "data-z",
						},
						PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimRetain,
					},
				},
			)

		k8sClient := clientBuilder.Build()
		reconciler := &VClusterSkunkReconciler{Client: k8sClient}

		report, err := reconciler.cleanupNamespacePVs(ctx, targetNS)
		Expect(err).NotTo(HaveOccurred())
		Expect(report.Observed).To(Equal(2))
		Expect(report.PatchedToDelete).To(Equal(1))
		Expect(report.DeleteRequested).To(Equal(2))
		Expect(report.RemainingCount()).To(Equal(0))

		var deletedPV corev1.PersistentVolume
		err = k8sClient.Get(ctx, client.ObjectKey{Name: "pv-target-retain"}, &deletedPV)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())

		err = k8sClient.Get(ctx, client.ObjectKey{Name: "pv-target-delete"}, &deletedPV)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())

		var untouchedPV corev1.PersistentVolume
		Expect(k8sClient.Get(ctx, client.ObjectKey{Name: "pv-other-retain"}, &untouchedPV)).To(Succeed())
		Expect(untouchedPV.Spec.PersistentVolumeReclaimPolicy).To(Equal(corev1.PersistentVolumeReclaimRetain))
	})

	It("ignores PVs that are not tied to a claim in the namespace", func() {
		ctx := context.Background()
		targetNS := "vcluster-demo"

		k8sClient := fake.NewClientBuilder().
			WithScheme(storageGuardrailScheme()).
			WithObjects(
				&corev1.PersistentVolume{
					ObjectMeta: metav1.ObjectMeta{Name: "pv-no-claim"},
					Spec: corev1.PersistentVolumeSpec{
						PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimRetain,
					},
				},
			).
			Build()

		reconciler := &VClusterSkunkReconciler{Client: k8sClient}
		report, err := reconciler.cleanupNamespacePVs(ctx, targetNS)
		Expect(err).NotTo(HaveOccurred())
		Expect(report.Observed).To(Equal(0))
		Expect(report.PatchedToDelete).To(Equal(0))
		Expect(report.DeleteRequested).To(Equal(0))
		Expect(report.RemainingCount()).To(Equal(0))

		var pv corev1.PersistentVolume
		Expect(k8sClient.Get(ctx, client.ObjectKey{Name: "pv-no-claim"}, &pv)).To(Succeed())
		Expect(pv.Spec.PersistentVolumeReclaimPolicy).To(Equal(corev1.PersistentVolumeReclaimRetain))
	})

	It("summarizes PV names for status messages", func() {
		Expect(summarizePVNames([]string{"pv-a", "pv-b", "pv-c"}, 2)).To(Equal("pv-a,pv-b,+1 more"))
		Expect(summarizePVNames([]string{"pv-a"}, 2)).To(Equal("pv-a"))
	})
})

func storageGuardrailScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	_ = corev1.AddToScheme(s)
	return s
}
