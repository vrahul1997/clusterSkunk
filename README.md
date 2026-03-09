# clusterSkunk

`clusterSkunk` is a Kubernetes Operator that turns each `VClusterSkunk` CR into a full ephemeral test platform.

Instead of just creating a vCluster, clusterSkunk also bootstraps baseline platform add-ons and enforces lifecycle cleanup.

## What clusterSkunk Provides

For every `VClusterSkunk`, clusterSkunk automatically:

1. Creates an isolated namespace (`vcluster-<name>`) in the host cluster.
2. Installs a vCluster control plane via Helm.
3. Installs a Prometheus operator stack inside the virtual cluster (`monitoring` namespace).
4. Applies baseline network security policies inside the virtual cluster default namespace:
   - `clusterskunk-default-deny-all` (deny ingress + egress)
   - `clusterskunk-allow-dns-egress` (allow DNS egress to `kube-system`)
5. Enforces TTL-based expiry and cleanup using finalizers.
6. Performs storage guardrails before removing finalizers if PVs are still attached.

This gives you a repeatable, short-lived, monitoring-ready test environment by default.

## Why This Is Useful

- Fast ephemeral integration environments per feature branch or pull request.
- Safer multi-tenant testing with secure-by-default networking.
- Built-in observability from the moment the vCluster is up.
- Automatic cleanup reduces cluster sprawl and cloud/storage cost.

## Quick Start

Install the operator:

```bash
kubectl apply -f dist/install.yaml
kubectl -n clusterskunk-system rollout status deploy/clusterskunk-controller-manager
```

Create an ephemeral vCluster:

```bash
kubectl apply -f demo.yaml
kubectl get vclusterskunks.platform.clusterskunk.io -o wide -w
```

Delete the operator:

```bash
kubectl delete -f dist/install.yaml
```

## Sample CR

```yaml
apiVersion: platform.clusterskunk.io/v1alpha1
kind: VClusterSkunk
metadata:
  name: demo
spec:
  ttlMinutes: 30
```

## Lifecycle

1. `Pending`: CR accepted, reconcile started.
2. `Installing`: vCluster + platform add-ons are being installed.
3. `Ready`: vCluster is ready with monitoring and baseline network policies.
4. `Deleting`: finalizer cleanup in progress (Helm uninstall, namespace teardown, storage guardrails).

## Notes and Expectations

- clusterSkunk needs outbound access to:
  - `https://charts.loft.sh` (vCluster chart)
  - `https://prometheus-community.github.io/helm-charts` (Prometheus chart)
- The default-deny policy applies to the `default` namespace inside each virtual cluster.
- If the controller image is not yet published when you apply installer YAML, the manager pod may show `ImagePullBackOff` until the tag becomes available.

## Architecture

```
Host Cluster
├── Namespace: vcluster-<name>
│   ├── vCluster control plane
│   └── syncer components
└── clusterSkunk Operator
    ├── Reconcile loop
    ├── Helm install/uninstall
    ├── Prometheus operator bootstrap (inside vCluster)
    ├── Baseline network policy bootstrap (inside vCluster)
    ├── TTL enforcement
    └── Finalizer-driven cleanup
```

## Tech Stack

- Go + Kubebuilder
- controller-runtime
- Helm Go SDK
- vCluster
- Kubernetes CRDs, status conditions, and finalizers

## License

Apache 2.0
