package k8s

// workloadKeys are emitted for Deployments and StatefulSets. Per-container
// keys are written "containers.*.<key>"; * is the container name.
var workloadKeys = []string{
	"workload.replicas", "workload.ready_replicas", "workload.containers",
	"containers.*.image", "containers.*.image_tag", "containers.*.image_digest",
	"containers.*.liveness_probe", "containers.*.readiness_probe", "containers.*.startup_probe",
	"containers.*.requests_cpu", "containers.*.requests_memory",
	"containers.*.limits_cpu", "containers.*.limits_memory",
	"topology.spread_constraints", "topology.spread_keys",
	"affinity.pod_anti_affinity", "affinity.pod_anti_affinity_required",
	"placement.pods", "placement.distinct_nodes", "placement.distinct_zones",
	"pdb.covered", "pdb.names", "hpa.covered",
}

// FactKeys is the canonical list of Fact keys per resource kind, for the
// Kubernetes check pack to code against.
var FactKeys = map[string][]string{
	"apps/v1/Deployment":  workloadKeys,
	"apps/v1/StatefulSet": workloadKeys,
	"policy/v1/PodDisruptionBudget": {
		"pdb.min_available", "pdb.max_unavailable", "pdb.disruptions_allowed", "pdb.selected_workloads",
	},
	"autoscaling/v2/HorizontalPodAutoscaler": {"hpa.min_replicas", "hpa.max_replicas", "hpa.target"},
	"v1/Node":                                {"node.zone", "node.ready"},
	"v1/Pod":                                 {"pod.node", "pod.zone", "pod.phase"},
	"v1/Service":                             {"service.type", "service.selector", "service.selected_pods"},
	"networking.k8s.io/v1/Ingress":           {"ingress.class", "ingress.hosts", "ingress.tls", "ingress.tls_hosts"},
	"cert-manager.io/v1/Certificate": {
		"certificate.secret_name", "certificate.dns_names", "certificate.not_after",
		"certificate.renewal_time", "certificate.ready",
	},
}
