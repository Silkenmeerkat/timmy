# Litmus drafts (engine `litmus`)

Read this to know what Timmy renders. You never write the manifest. Litmus is an alternative engine for `k8s.pod_kill`, `k8s.cpu_stress` and `k8s.network_delay` only.

## Contents
- ChaosEngine
- Experiments
- Probe

## ChaosEngine

apiVersion `litmuschaos.io/v1alpha1`, kind `ChaosEngine`, `engineState: active`. `appinfo` holds the namespace, the label selector and the workload kind (deployment or statefulset). The `chaosServiceAccount` is `REPLACE_ME_LITMUS_SERVICE_ACCOUNT`.

## Experiments

| Catalog action | Litmus experiment |
|---|---|
| `k8s.pod_kill` | pod-delete |
| `k8s.cpu_stress` | pod-cpu-hog |
| `k8s.network_delay` | pod-network-latency |

`TOTAL_CHAOS_DURATION` is `duration_s` and `PODS_AFFECTED_PERC` is `max_capacity_pct`.

## Probe

One continuous HTTP probe hits `REPLACE_ME_SERVICE` in the target namespace. A human supplies the real health endpoint before the draft is used.
