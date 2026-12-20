# Demo: scan a kind cluster

This is a manual end-to-end check. It is not part of `make test`.
It needs [kind](https://kind.sigs.k8s.io/), Docker and `kubectl`.
Timmy only reads the cluster. The only thing that changes it is your `kubectl apply` below.

## Run it

From this directory:

```bash
# 1. A throwaway one-node cluster. The context is named kind-timmy-demo.
kind create cluster --name timmy-demo --config kind-cluster.yaml

# 2. Apply the fragile workloads and wait for the pods.
kubectl --context kind-timmy-demo apply -f bad-app.yaml
kubectl --context kind-timmy-demo -n timmy-demo wait --for=condition=Available deployment --all --timeout=120s

# 3. Build Timmy (from the repository root) and scan.
(cd ../.. && go build -o /tmp/timmy ./cmd/timmy)
/tmp/timmy scan --config timmy.yaml --state-dir /tmp/timmy-demo-state

# 4. Read the report, then delete the cluster.
less timmy-report/report.md
kind delete cluster --name timmy-demo
```

## What you should see

| Workload | Findings |
|---|---|
| `fragile-api` | `k8s.workload.single_replica`, `latest_tag`, `no_readiness`, `no_liveness`, `no_resources` |
| `crowded-web` | `k8s.workload.no_pdb`, `no_hpa`, `single_node`, `no_resources` |

Notes:

- `k8s.workload.single_zone` stays silent. kind nodes report no zone, and Timmy treats an unknown zone as unknown, not as a failure.
- The scan also reads the system namespaces, so you may see more findings for kind's own workloads.
- This demo has not been run in CI. If a finding differs from the table, trust the report and open an issue.
- To scan a real cluster, give Timmy a kubeconfig whose user is bound to the read-only role in [docs/rbac](../../docs/rbac/timmy-viewer.yaml).
