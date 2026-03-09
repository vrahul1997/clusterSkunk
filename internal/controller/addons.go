package controller

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/vrahul1997/clusterskunk/api/v1alpha1"
	"github.com/vrahul1997/clusterskunk/internal/helmx"
)

const (
	addonMonitoringNamespace   = "monitoring"
	addonPrometheusReleaseName = "clusterskunk-monitoring"
	addonPrometheusRepoURL     = "https://prometheus-community.github.io/helm-charts"
	addonPrometheusChartName   = "kube-prometheus-stack"
)

var kubeconfigSecretDataKeys = []string{"config", "kubeconfig", "value"}

func (r *VClusterSkunkReconciler) ensureVClusterAddons(
	ctx context.Context,
	key client.ObjectKey,
	resource *platformv1alpha1.VClusterSkunk,
	releaseName string,
	nsName string,
	expireAt *metav1.Time,
	l logr.Logger,
) (bool, ctrl.Result, error) {
	kubeconfig, err := r.getVClusterKubeconfig(ctx, nsName, releaseName)
	if err != nil {
		msg := "Waiting for vCluster kubeconfig secret: " + err.Error()
		if serr := r.updatePhaseStatus(
			ctx,
			key,
			resource,
			platformv1alpha1.PhaseInstalling,
			msg,
			releaseName,
			nsName,
			expireAt,
		); serr != nil {
			l.Error(serr, "status update failed", "phase", "installing")
		}
		l.Info("reconcile", "section", "addons", "action", "wait_kubeconfig", "reason", err.Error())
		return false, ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
	}

	kubeconfig, err = r.rewriteVClusterKubeconfigForInClusterAccess(ctx, kubeconfig, nsName, releaseName)
	if err != nil {
		msg := "Waiting for vCluster API endpoint: " + err.Error()
		_ = r.updatePhaseStatus(
			ctx,
			key,
			resource,
			platformv1alpha1.PhaseInstalling,
			msg,
			releaseName,
			nsName,
			expireAt,
		)
		return false, ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
	}

	if err := ensureVirtualClusterNamespace(ctx, kubeconfig, addonMonitoringNamespace); err != nil {
		msg := "Waiting for virtual cluster API readiness: " + err.Error()
		_ = r.updatePhaseStatus(
			ctx,
			key,
			resource,
			platformv1alpha1.PhaseInstalling,
			msg,
			releaseName,
			nsName,
			expireAt,
		)
		return false, ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
	}

	applied, err := helmx.EnsureRepoChartInstalledWithKubeconfig(
		kubeconfig,
		addonMonitoringNamespace,
		addonPrometheusReleaseName,
		addonPrometheusRepoURL,
		addonPrometheusChartName,
		"",
		defaultPrometheusStackValues(),
	)
	if err != nil {
		msg := "Prometheus operator bootstrap failed: " + err.Error()
		_ = r.updatePhaseStatus(
			ctx,
			key,
			resource,
			platformv1alpha1.PhaseInstalling,
			msg,
			releaseName,
			nsName,
			expireAt,
		)
		l.Error(err, "prometheus operator bootstrap failed")
		return false, ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
	}

	deployed, err := helmx.IsReleaseDeployedWithKubeconfig(kubeconfig, addonMonitoringNamespace, addonPrometheusReleaseName)
	if err != nil {
		l.Error(err, "prometheus release status check failed")
		return false, ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
	}
	if !deployed {
		_ = r.updatePhaseStatus(
			ctx,
			key,
			resource,
			platformv1alpha1.PhaseInstalling,
			"Waiting for Prometheus operator stack to become deployed",
			releaseName,
			nsName,
			expireAt,
		)
		return false, ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
	}

	if err := applyBaselineDefaultNamespaceNetworkPolicies(ctx, kubeconfig); err != nil {
		l.Error(err, "failed to apply baseline network policies")
		_ = r.updatePhaseStatus(
			ctx,
			key,
			resource,
			platformv1alpha1.PhaseInstalling,
			"Applying baseline network policies failed: "+err.Error(),
			releaseName,
			nsName,
			expireAt,
		)
		return false, ctrl.Result{RequeueAfter: waitRequeueAfter}, nil
	}

	if applied {
		l.Info("reconcile", "section", "addons", "action", "prometheus_applied", "release", addonPrometheusReleaseName, "ns", addonMonitoringNamespace)
	}

	return true, ctrl.Result{}, nil
}

func (r *VClusterSkunkReconciler) uninstallVClusterAddonsBestEffort(
	ctx context.Context,
	hostNamespace string,
	releaseName string,
	l logr.Logger,
) {
	kubeconfig, err := r.getVClusterKubeconfig(ctx, hostNamespace, releaseName)
	if err != nil {
		l.Info("reconcile", "phase", "delete", "action", "skip_addon_uninstall", "reason", err.Error())
		return
	}

	if err := helmx.UninstallReleaseWithKubeconfig(kubeconfig, addonMonitoringNamespace, addonPrometheusReleaseName); err != nil {
		l.Error(err, "failed to uninstall vCluster addon release", "release", addonPrometheusReleaseName, "ns", addonMonitoringNamespace)
		return
	}

	l.Info("reconcile", "phase", "delete", "action", "addon_uninstall", "release", addonPrometheusReleaseName, "ns", addonMonitoringNamespace)
}

func (r *VClusterSkunkReconciler) getVClusterKubeconfig(
	ctx context.Context,
	hostNamespace string,
	releaseName string,
) ([]byte, error) {
	candidates := []string{"vc-" + releaseName, releaseName}
	for _, secretName := range candidates {
		secret := &corev1.Secret{}
		err := r.Get(ctx, client.ObjectKey{Namespace: hostNamespace, Name: secretName}, secret)
		if err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return nil, fmt.Errorf("get kubeconfig secret %s/%s: %w", hostNamespace, secretName, err)
		}

		if kubeconfig, ok := kubeconfigFromSecret(secret); ok {
			return kubeconfig, nil
		}
		return nil, fmt.Errorf("secret %s/%s missing kubeconfig key (expected one of: %s)", hostNamespace, secretName, strings.Join(kubeconfigSecretDataKeys, ", "))
	}

	secretList := &corev1.SecretList{}
	if err := r.List(ctx, secretList, client.InNamespace(hostNamespace)); err != nil {
		return nil, fmt.Errorf("list secrets in %s: %w", hostNamespace, err)
	}
	for i := range secretList.Items {
		secret := &secretList.Items[i]
		if secret.Labels["release"] != releaseName && !strings.Contains(secret.Name, releaseName) {
			continue
		}
		if kubeconfig, ok := kubeconfigFromSecret(secret); ok {
			return kubeconfig, nil
		}
	}

	return nil, fmt.Errorf("kubeconfig secret not found (tried %s/vc-%s and %s/%s)", hostNamespace, releaseName, hostNamespace, releaseName)
}

func (r *VClusterSkunkReconciler) rewriteVClusterKubeconfigForInClusterAccess(
	ctx context.Context,
	kubeconfig []byte,
	hostNamespace string,
	releaseName string,
) ([]byte, error) {
	cfg, err := clientcmd.Load(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig from secret: %w", err)
	}

	endpoint, err := r.resolveVClusterServiceEndpoint(ctx, hostNamespace, releaseName)
	if err != nil {
		return nil, err
	}

	changed := false
	for _, cluster := range cfg.Clusters {
		if cluster == nil {
			continue
		}
		if shouldRewriteKubeAPIServer(cluster.Server) {
			cluster.Server = endpoint
			changed = true
		}
	}

	if !changed {
		return kubeconfig, nil
	}

	out, err := clientcmd.Write(*cfg)
	if err != nil {
		return nil, fmt.Errorf("write rewritten kubeconfig: %w", err)
	}
	return out, nil
}

func shouldRewriteKubeAPIServer(server string) bool {
	if server == "" {
		return true
	}

	u, err := url.Parse(server)
	if err != nil {
		return true
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "0.0.0.0"
}

func (r *VClusterSkunkReconciler) resolveVClusterServiceEndpoint(
	ctx context.Context,
	hostNamespace string,
	releaseName string,
) (string, error) {
	candidateNames := []string{releaseName, "vcluster", "vc-" + releaseName}
	for _, name := range candidateNames {
		svc := &corev1.Service{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: hostNamespace, Name: name}, svc); err == nil {
			return serviceHTTPSURL(svc), nil
		}
	}

	svcList := &corev1.ServiceList{}
	if err := r.List(ctx, svcList, client.InNamespace(hostNamespace)); err != nil {
		return "", fmt.Errorf("list services in %s: %w", hostNamespace, err)
	}
	for i := range svcList.Items {
		svc := &svcList.Items[i]
		if isLikelyVClusterService(svc, releaseName) {
			return serviceHTTPSURL(svc), nil
		}
	}

	return "", fmt.Errorf("vCluster service not found in namespace %s for release %s", hostNamespace, releaseName)
}

func isLikelyVClusterService(svc *corev1.Service, releaseName string) bool {
	if svc == nil {
		return false
	}

	if svc.Labels["release"] == releaseName || svc.Labels["app.kubernetes.io/instance"] == releaseName {
		return true
	}
	if strings.Contains(svc.Name, releaseName) {
		return true
	}
	return svc.Spec.Selector["release"] == releaseName || svc.Spec.Selector["app.kubernetes.io/instance"] == releaseName
}

func serviceHTTPSURL(svc *corev1.Service) string {
	port := int32(443)
	for _, p := range svc.Spec.Ports {
		if p.Port == 443 || strings.EqualFold(p.Name, "https") {
			port = p.Port
			break
		}
	}
	if port == 0 && len(svc.Spec.Ports) > 0 {
		port = svc.Spec.Ports[0].Port
	}
	return fmt.Sprintf("https://%s.%s.svc:%d", svc.Name, svc.Namespace, port)
}

func kubeconfigFromSecret(secret *corev1.Secret) ([]byte, bool) {
	for _, key := range kubeconfigSecretDataKeys {
		if val, ok := secret.Data[key]; ok && len(val) > 0 {
			return val, true
		}
	}
	return nil, false
}

func defaultPrometheusStackValues() map[string]any {
	return map[string]any{
		"alertmanager": map[string]any{
			"enabled": false,
		},
		"kubeEtcd": map[string]any{
			"enabled": false,
		},
		"kubeControllerManager": map[string]any{
			"enabled": false,
		},
		"kubeScheduler": map[string]any{
			"enabled": false,
		},
		"kubeProxy": map[string]any{
			"enabled": false,
		},
	}
}

func ensureVirtualClusterNamespace(ctx context.Context, kubeconfig []byte, namespace string) error {
	clientset, err := newVClusterClientset(kubeconfig)
	if err != nil {
		return err
	}

	if _, err := clientset.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{}); err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get namespace %q in vCluster: %w", namespace, err)
		}
		if _, err := clientset.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: namespace},
		}, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("create namespace %q in vCluster: %w", namespace, err)
		}
	}

	return nil
}

func applyBaselineDefaultNamespaceNetworkPolicies(ctx context.Context, kubeconfig []byte) error {
	clientset, err := newVClusterClientset(kubeconfig)
	if err != nil {
		return err
	}

	policies := []*networkingv1.NetworkPolicy{
		defaultDenyAllPolicy(),
		allowDNSEgressPolicy(),
	}
	for _, p := range policies {
		if err := upsertNetworkPolicy(ctx, clientset, p); err != nil {
			return err
		}
	}

	return nil
}

func upsertNetworkPolicy(ctx context.Context, clientset kubernetes.Interface, desired *networkingv1.NetworkPolicy) error {
	current, err := clientset.NetworkingV1().NetworkPolicies(desired.Namespace).Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			if _, err := clientset.NetworkingV1().NetworkPolicies(desired.Namespace).Create(ctx, desired, metav1.CreateOptions{}); err != nil {
				return fmt.Errorf("create networkpolicy %s/%s: %w", desired.Namespace, desired.Name, err)
			}
			return nil
		}
		return fmt.Errorf("get networkpolicy %s/%s: %w", desired.Namespace, desired.Name, err)
	}

	desired.ResourceVersion = current.ResourceVersion
	if _, err := clientset.NetworkingV1().NetworkPolicies(desired.Namespace).Update(ctx, desired, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update networkpolicy %s/%s: %w", desired.Namespace, desired.Name, err)
	}

	return nil
}

func defaultDenyAllPolicy() *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "clusterskunk-default-deny-all",
			Namespace: "default",
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "clusterskunk",
			},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{
				networkingv1.PolicyTypeIngress,
				networkingv1.PolicyTypeEgress,
			},
		},
	}
}

func allowDNSEgressPolicy() *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "clusterskunk-allow-dns-egress",
			Namespace: "default",
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "clusterskunk",
			},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{
				networkingv1.PolicyTypeEgress,
			},
			Egress: []networkingv1.NetworkPolicyEgressRule{
				{
					To: []networkingv1.NetworkPolicyPeer{
						{
							NamespaceSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{
									"kubernetes.io/metadata.name": "kube-system",
								},
							},
						},
					},
					Ports: []networkingv1.NetworkPolicyPort{
						{
							Protocol: func() *corev1.Protocol {
								p := corev1.ProtocolUDP
								return &p
							}(),
							Port: func() *intstr.IntOrString {
								p := intstr.FromInt(53)
								return &p
							}(),
						},
						{
							Protocol: func() *corev1.Protocol {
								p := corev1.ProtocolTCP
								return &p
							}(),
							Port: func() *intstr.IntOrString {
								p := intstr.FromInt(53)
								return &p
							}(),
						},
					},
				},
			},
		},
	}
}

func newVClusterClientset(kubeconfig []byte) (kubernetes.Interface, error) {
	restConfig, err := clientcmd.RESTConfigFromKubeConfig(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("build vCluster REST config: %w", err)
	}
	clientset, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("build vCluster clientset: %w", err)
	}
	return clientset, nil
}
