# clusterSkunk 🦨

clusterSkunk is a Kubernetes Operator that provisions and manages vClusters automatically.

It turns vCluster into a lifecycle-managed, multi-tenant platform component by handling:

- Namespace creation
- Helm-based vCluster installation
- TTL-based automatic expiry
- Clean teardown using Kubernetes finalizers

Think of it as:

> vCluster-as-a-Service powered by a Kubernetes Operator.

---

## 🚀 What It Does

When you create a `VClusterSkunk` resource:

```yaml
apiVersion: platform.clusterskunk.io/v1alpha1
kind: VClusterSkunk
metadata:
    name: demo
spec:
    ttlMinutes: 5
```

clusterSkunk will:

1. Create namespace `vcluster-demo`
2. Install vCluster into that namespace using Helm
3. Start TTL countdown
4. On expiry:
    - Uninstall Helm release
    - Delete namespace
    - Remove the CR cleanly

This ensures fully automated provisioning and cleanup of virtual clusters.

---

## ⚡ Quick Install (One Command)

Install the operator into any Kubernetes cluster:

```bash
kubectl apply -f dist/install.yaml
```

Verify:

```bash
kubectl get pods -n clusterskunk-system
```

---

## 🧪 Create a vCluster

Use the provided `demo.yaml`:

```bash
kubectl apply -f demo.yaml
```

Check:

```bash
kubectl get ns
vcluster list
```

You should see:

```
vcluster-demo
```

After `ttlMinutes` expires, everything is automatically cleaned up.

---

## 🧹 Uninstall

```bash
kubectl delete -f dist/install.yaml
```

---

## 🏗 Architecture

```
Host Cluster
 ├── Namespace: vcluster-<name>
 │    ├── vcluster control plane
 │    └── synced tenant workloads
 └── clusterSkunk Operator
      ├── Reconcile loop
      ├── Helm install/uninstall
      ├── TTL enforcement
      └── Finalizer cleanup
```

---

## 🔮 Future Roadmap

clusterSkunk is evolving into a more powerful multi-tenant platform operator.

Planned enhancements:

- 📊 Prometheus integration for per-tenant metrics and usage visibility
- 📈 ResourceQuota automation and overcommit detection
- 🌐 Gateway API / Traefik integration for exposing vClusters
- 🔐 Default RBAC, NetworkPolicy, and security baselines
- 🚨 Noisy-neighbor detection and guardrails
- 📦 Pre-configured observability stack for testing environments

Goal:

> Ship vClusters with platform-grade defaults ready for testing, experimentation, and multi-tenant environments.

---

## 🛠 Tech Stack

- Go
- Kubebuilder
- controller-runtime
- Helm Go SDK
- vCluster
- Kubernetes CRDs & Finalizers

---

## License

Apache 2.0
