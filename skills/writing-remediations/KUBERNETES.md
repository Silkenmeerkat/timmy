# Kubernetes remediations

## Contents

- Rules
- Preferred patterns

## Rules

- A snippet is a manifest fragment with `apiVersion:` and `kind:` lines, naming the workload and namespace from the Finding.
- Show only the fields that change plus the keys needed to locate them.
- Never use `kubectl delete`, `--force` or recreate-by-deletion.

## Preferred patterns

| Finding | Change |
|---|---|
| No memory or CPU limit | `resources.requests` and `resources.limits` on the container |
| Image tag `latest` | pin `image:` to an explicit version tag or digest |
| Single replica | `replicas: 2` or more, plus a PodDisruptionBudget |
| No liveness or readiness probe | add `readinessProbe` and `livenessProbe` for the container's port |
| Privileged container | `securityContext.privileged: false`, `allowPrivilegeEscalation: false` |
| No HPA on a scaled workload | add a `HorizontalPodAutoscaler` targeting the Deployment |
