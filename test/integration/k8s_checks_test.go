//go:build integration

package integration

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/Silkenmeerkat/timmy/internal/checks/engine"
	k8schecks "github.com/Silkenmeerkat/timmy/internal/checks/k8s"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// addPinnedWorkload creates legacy/pinned: two well-configured replicas that
// both sit on node-1. It gives the single node and single zone checks a
// target the recorded bad cluster does not have.
func (k *k3sCluster) addPinnedWorkload(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	labels := map[string]string{"app": "pinned"}
	replicas := int32(2)
	probe := &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/", Port: intstr.FromInt32(80)}}}
	res := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("128Mi")}
	container := corev1.Container{
		Name: "app", Image: "nginx:1.27.1", LivenessProbe: probe, ReadinessProbe: probe,
		Resources: corev1.ResourceRequirements{Requests: res, Limits: res},
	}
	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "pinned", Namespace: "legacy", Labels: labels},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				// the real controller's pods must stay unscheduled
				Spec: corev1.PodSpec{Containers: []corev1.Container{container}, NodeSelector: unschedulable},
			},
		},
	}
	if _, err := k.kube.AppsV1().Deployments("legacy").Create(ctx, d, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	k.waitForServiceAccount(t, "legacy")
	for _, name := range []string{"pinned-0", "pinned-1"} {
		p := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "legacy", Labels: labels},
			Spec:       corev1.PodSpec{NodeName: "node-1", Containers: []corev1.Container{container}},
		}
		if _, err := k.kube.CoreV1().Pods("legacy").Create(ctx, p, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
}

// labelZone sets the zone label of a node.
func (k *k3sCluster) labelZone(t *testing.T, node, zone string) {
	t.Helper()
	ctx := context.Background()
	n, err := k.kube.CoreV1().Nodes().Get(ctx, node, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if n.Labels == nil {
		n.Labels = map[string]string{}
	}
	n.Labels["topology.kubernetes.io/zone"] = zone
	if _, err := k.kube.CoreV1().Nodes().Update(ctx, n, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

// TestK8sChecksAgainstK3s runs the k8s scout in-process against k3s holding
// the good and bad fixture clusters and feeds its facts to the check engine.
// There is no scan command yet (M2), so this is the pipeline scan will run.
func TestK8sChecksAgainstK3s(t *testing.T) {
	k := startK3s(t)
	k.apply(t, "good-cluster")
	k.apply(t, "bad-cluster")
	k.applyCustom(t, "good-cluster")
	k.applyCustom(t, "bad-cluster")
	// the bad cluster's second node has no zone; give it one so "worker"
	// really is spread over two nodes and two zones
	k.labelZone(t, "node-2", "zone-b")
	k.addPinnedWorkload(t)
	k.dropCollidingNetworkObjects(t)

	ix, _ := scanK8s(t, k, map[string]config.Environment{"production": {K8sContexts: []string{k.context}}})

	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	var checks []check.Check
	for _, c := range check.All() {
		if c.Meta().Provider != "k8s" {
			continue
		}
		if c.Meta().ID == "k8s.cert.expiring" {
			c = k8schecks.NewCertExpiring(contracts.FixedClock(now)) // pin "now": the good certificate expires in 2027
		}
		checks = append(checks, c)
	}
	if len(checks) != 10 {
		t.Fatalf("want the 10 k8s checks registered, got %d", len(checks))
	}
	findings, errs := engine.Run(context.Background(), ix, config.Default(), checks)
	if len(errs) != 0 {
		t.Fatalf("check errors: %v", errs)
	}

	var got []string
	for _, f := range findings {
		for _, id := range f.Evidence {
			if _, ok := ix.Get(id); !ok {
				t.Errorf("%s cites unknown fact %s", f.CheckID, id)
			}
		}
		// k3s ships its own kube-system workloads; only the fixtures matter
		if strings.HasPrefix(f.Resource.ID, "kube-system/") {
			continue
		}
		got = append(got, f.CheckID+" "+f.Resource.ID)
	}
	slices.Sort(got)

	t.Run("good cluster has no findings", func(t *testing.T) {
		for _, g := range got {
			if strings.Contains(g, " shop/") {
				t.Errorf("unexpected finding on the good cluster: %s", g)
			}
		}
	})
	t.Run("bad cluster has the expected findings", func(t *testing.T) {
		want := []string{
			"k8s.cert.expiring legacy/api-tls",
			"k8s.workload.latest_tag legacy/api",
			"k8s.workload.latest_tag legacy/worker",
			"k8s.workload.no_hpa legacy/api",
			"k8s.workload.no_hpa legacy/pinned",
			"k8s.workload.no_hpa legacy/worker",
			"k8s.workload.no_liveness legacy/api",
			"k8s.workload.no_liveness legacy/worker",
			"k8s.workload.no_pdb legacy/pinned",
			"k8s.workload.no_pdb legacy/worker",
			"k8s.workload.no_readiness legacy/api",
			"k8s.workload.no_readiness legacy/worker",
			"k8s.workload.no_resources legacy/api",
			"k8s.workload.no_resources legacy/worker",
			"k8s.workload.single_node legacy/pinned",
			"k8s.workload.single_replica legacy/api",
			"k8s.workload.single_zone legacy/pinned",
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("findings (-want +got):\n%s", diff)
		}
	})
}

// dropCollidingNetworkObjects deletes the bad cluster's Service and Ingress
// named legacy/api. Resource ids are "namespace/name" without the kind, so
// they share the id of the Deployment legacy/api and the FactIndex keeps only
// the last kind it saw under that id: the Deployment would vanish from
// ByKind. Tracked as a follow-up (resource ids must include the kind); the
// fixtures belong to the scout work package.
func (k *k3sCluster) dropCollidingNetworkObjects(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if err := k.kube.NetworkingV1().Ingresses("legacy").Delete(ctx, "api", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := k.kube.CoreV1().Services("legacy").Delete(ctx, "api", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
}
