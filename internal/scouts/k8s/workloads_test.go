package k8s

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestDeploymentFactsGoodCluster(t *testing.T) {
	got := newRig(t, "good-cluster").mustCollect(t)
	const d = "apps/v1/Deployment"
	checkFacts(t, got, []factCase{
		{d, "shop/web", "workload.replicas", 3},
		{d, "shop/web", "workload.ready_replicas", 3},
		{d, "shop/web", "workload.containers", []string{"app"}},
		{d, "shop/web", "containers.app.image", "nginx:1.27.1"},
		{d, "shop/web", "containers.app.image_tag", "1.27.1"},
		{d, "shop/web", "containers.app.image_digest", false},
		{d, "shop/web", "containers.app.liveness_probe", true},
		{d, "shop/web", "containers.app.readiness_probe", true},
		{d, "shop/web", "containers.app.startup_probe", true},
		{d, "shop/web", "containers.app.requests_cpu", "100m"},
		{d, "shop/web", "containers.app.requests_memory", "128Mi"},
		{d, "shop/web", "containers.app.limits_cpu", "500m"},
		{d, "shop/web", "containers.app.limits_memory", "256Mi"},
		{d, "shop/web", "topology.spread_constraints", 2},
		{d, "shop/web", "topology.spread_keys", []string{"kubernetes.io/hostname", "topology.kubernetes.io/zone"}},
		{d, "shop/web", "affinity.pod_anti_affinity", true},
		{d, "shop/web", "affinity.pod_anti_affinity_required", false},
	})
}

func TestStatefulSetFactsGoodCluster(t *testing.T) {
	got := newRig(t, "good-cluster").mustCollect(t)
	const s = "apps/v1/StatefulSet"
	checkFacts(t, got, []factCase{
		{s, "shop/db", "workload.replicas", 3},
		{s, "shop/db", "workload.containers", []string{"postgres", "exporter"}},
		{s, "shop/db", "containers.postgres.image_tag", "16.4"},
		{s, "shop/db", "containers.exporter.image_tag", nil},
		{s, "shop/db", "containers.exporter.image_digest", true},
		{s, "shop/db", "containers.exporter.liveness_probe", false},
		{s, "shop/db", "containers.exporter.readiness_probe", true},
		{s, "shop/db", "containers.postgres.limits_cpu", "1"},
		{s, "shop/db", "topology.spread_constraints", 0},
		{s, "shop/db", "topology.spread_keys", []string{}},
		{s, "shop/db", "affinity.pod_anti_affinity", true},
		{s, "shop/db", "affinity.pod_anti_affinity_required", true},
	})
}

func TestWorkloadFactsBadCluster(t *testing.T) {
	got := newRig(t, "bad-cluster").mustCollect(t)
	const d = "apps/v1/Deployment"
	checkFacts(t, got, []factCase{
		// spec.replicas unset means 1.
		{d, "legacy/api", "workload.replicas", 1},
		{d, "legacy/api", "containers.api.image_tag", "latest"},
		{d, "legacy/api", "containers.api.liveness_probe", false},
		{d, "legacy/api", "containers.api.readiness_probe", false},
		{d, "legacy/api", "containers.api.startup_probe", false},
		{d, "legacy/api", "containers.api.requests_cpu", nil},
		{d, "legacy/api", "containers.api.limits_memory", nil},
		{d, "legacy/api", "affinity.pod_anti_affinity", false},
		{d, "legacy/worker", "workload.ready_replicas", 2},
		// untagged images are implicitly :latest, also when the registry has a port.
		{d, "legacy/worker", "containers.worker.image_tag", "latest"},
		{d, "legacy/worker", "containers.worker.requests_cpu", "100m"},
		{d, "legacy/worker", "containers.worker.requests_memory", nil},
		{d, "legacy/worker", "containers.worker.limits_cpu", nil},
	})
	if f, _ := got.find("legacy/api", "workload.replicas"); f.Source != "k8s:apps/v1:deployments" {
		t.Errorf("Source = %q", f.Source)
	}
}

func TestPlacementAndPDBCoverageGoodCluster(t *testing.T) {
	got := newRig(t, "good-cluster").mustCollect(t)
	const d, s = "apps/v1/Deployment", "apps/v1/StatefulSet"
	checkFacts(t, got, []factCase{
		// web-old is Succeeded on node-a and must not count.
		{d, "shop/web", "placement.pods", 3},
		{d, "shop/web", "placement.distinct_nodes", 3},
		{d, "shop/web", "placement.distinct_zones", 3},
		{d, "shop/web", "pdb.covered", true},
		{d, "shop/web", "pdb.names", []string{"web"}},
		{d, "shop/web", "hpa.covered", true},
		{s, "shop/db", "placement.distinct_nodes", 3},
		{s, "shop/db", "pdb.covered", true},
		{s, "shop/db", "hpa.covered", false},
	})
	if f, _ := got.find("shop/web", "placement.distinct_nodes"); f.Source != "k8s:derived" {
		t.Errorf("derived fact Source = %q, want k8s:derived", f.Source)
	}
}

func TestPlacementAndPDBCoverageBadCluster(t *testing.T) {
	got := newRig(t, "bad-cluster").mustCollect(t)
	const d = "apps/v1/Deployment"
	checkFacts(t, got, []factCase{
		{d, "legacy/api", "placement.distinct_nodes", 1},
		{d, "legacy/api", "placement.distinct_zones", 1},
		// worker: two pods on node-1 (zone-a), one on node-2 (no zone label),
		// one pending without a node.
		{d, "legacy/worker", "placement.pods", 3},
		{d, "legacy/worker", "placement.distinct_nodes", 2},
		{d, "legacy/worker", "placement.distinct_zones", 1},
		// the only PDB selects app=ghost.
		{d, "legacy/worker", "pdb.covered", false},
		{d, "legacy/worker", "pdb.names", []string{}},
		{d, "legacy/api", "pdb.covered", false},
	})
}

func TestPDBFacts(t *testing.T) {
	good := newRig(t, "good-cluster").mustCollect(t)
	const p = "policy/v1/PodDisruptionBudget"
	checkFacts(t, good, []factCase{
		{p, "shop/web", "pdb.min_available", "2"},
		{p, "shop/web", "pdb.max_unavailable", nil},
		{p, "shop/web", "pdb.disruptions_allowed", 1},
		{p, "shop/web", "pdb.selected_workloads", []string{"Deployment/web"}},
		{p, "shop/db", "pdb.min_available", nil},
		{p, "shop/db", "pdb.max_unavailable", "1"},
		{p, "shop/db", "pdb.selected_workloads", []string{"StatefulSet/db"}},
	})
	bad := newRig(t, "bad-cluster").mustCollect(t)
	checkFacts(t, bad, []factCase{
		{p, "legacy/ghost", "pdb.min_available", "50%"},
		{p, "legacy/ghost", "pdb.disruptions_allowed", 0},
		{p, "legacy/ghost", "pdb.selected_workloads", []string{}},
	})
}

func TestHPAFacts(t *testing.T) {
	got := newRig(t, "good-cluster").mustCollect(t)
	const h = "autoscaling/v2/HorizontalPodAutoscaler"
	checkFacts(t, got, []factCase{
		{h, "shop/web", "hpa.min_replicas", 3},
		{h, "shop/web", "hpa.max_replicas", 10},
		{h, "shop/web", "hpa.target", "Deployment/web"},
	})
}

func TestHPADefaultsMinReplicasToOne(t *testing.T) {
	r := newRig(t, "good-cluster")
	h, err := r.kube.AutoscalingV2().HorizontalPodAutoscalers("shop").Get(context.Background(), "web", metaGet)
	if err != nil {
		t.Fatal(err)
	}
	h.Spec.MinReplicas = nil
	if _, err := r.kube.AutoscalingV2().HorizontalPodAutoscalers("shop").Update(context.Background(), h, metaUpdate); err != nil {
		t.Fatal(err)
	}
	checkFacts(t, r.mustCollect(t), []factCase{{"autoscaling/v2/HorizontalPodAutoscaler", "shop/web", "hpa.min_replicas", 1}})
}

func TestInvalidPDBSelectorCoversNothing(t *testing.T) {
	r := newRig(t, "good-cluster")
	p, err := r.kube.PolicyV1().PodDisruptionBudgets("shop").Get(context.Background(), "web", metaGet)
	if err != nil {
		t.Fatal(err)
	}
	p.Spec.Selector = &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "app", Operator: "Bogus"}}}
	if _, err := r.kube.PolicyV1().PodDisruptionBudgets("shop").Update(context.Background(), p, metaUpdate); err != nil {
		t.Fatal(err)
	}
	checkFacts(t, r.mustCollect(t), []factCase{{"apps/v1/Deployment", "shop/web", "pdb.covered", false}})
}

func TestEmptyPDBSelectorCoversEveryWorkloadInTheNamespace(t *testing.T) {
	r := newRig(t, "good-cluster")
	p, err := r.kube.PolicyV1().PodDisruptionBudgets("shop").Get(context.Background(), "web", metaGet)
	if err != nil {
		t.Fatal(err)
	}
	p.Spec.Selector = &metav1.LabelSelector{}
	if _, err := r.kube.PolicyV1().PodDisruptionBudgets("shop").Update(context.Background(), p, metaUpdate); err != nil {
		t.Fatal(err)
	}
	checkFacts(t, r.mustCollect(t), []factCase{
		{"apps/v1/StatefulSet", "shop/db", "pdb.names", []string{"db", "web"}},
	})
}

func TestPDBInAnotherNamespaceDoesNotCover(t *testing.T) {
	r := newRig(t, "good-cluster")
	for _, name := range []string{"web", "db"} {
		p, _ := r.kube.PolicyV1().PodDisruptionBudgets("shop").Get(context.Background(), name, metaGet)
		_ = r.kube.PolicyV1().PodDisruptionBudgets("shop").Delete(context.Background(), name, metav1.DeleteOptions{})
		p.Namespace, p.ResourceVersion = "elsewhere", ""
		if _, err := r.kube.PolicyV1().PodDisruptionBudgets("elsewhere").Create(context.Background(), p, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	checkFacts(t, r.mustCollect(t), []factCase{{"apps/v1/Deployment", "shop/web", "pdb.covered", false}})
}
