# Chaos Mesh drafts (engine `chaos_mesh`)

Read this to know what Timmy renders. You never write the manifest.

## Contents
- Kinds
- Mode and capacity
- Selectors

## Kinds

| Catalog action | Kind | Fault |
|---|---|---|
| `k8s.pod_kill` | PodChaos | action pod-kill |
| `k8s.node_drain_sim` | PodChaos | pod-kill for pods on one node; nothing is cordoned or evicted |
| `k8s.cpu_stress` | StressChaos | CPU stressors |
| `k8s.network_delay` | NetworkChaos | action delay |
| `k8s.zone_partition` | NetworkChaos | action partition, external target placeholder `REPLACE_ME_CIDR` |

All use apiVersion `chaos-mesh.org/v1alpha1` and carry the Finding id and hypothesis as annotations.

## Mode and capacity

`mode: one` when `max_targets` is 1, otherwise `mode: fixed-percent` with `value` set to `max_capacity_pct`. The node drain simulation always uses fixed-percent. Never ask for a higher percentage than the request carries.

## Selectors

The target `namespace/name` becomes `selector.namespaces` and the pod labels come from the target's tags, or `app=<name>` when it has none. A node target selects by node name.
