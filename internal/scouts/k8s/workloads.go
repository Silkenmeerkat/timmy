package k8s

import (
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	srcDerived = "k8s:derived"
)

// workload is the common view of a Deployment or StatefulSet.
type workload struct {
	kind, id, ns, name string
	kindName           string // "Deployment" or "StatefulSet"
	labels             map[string]string
	source             string
	replicas           *int32
	ready              int32
	selector           *metav1.LabelSelector
	template           corev1.PodTemplateSpec
}

func deploymentView(d *appsv1.Deployment) workload {
	return workload{
		kind: "apps/v1/Deployment", kindName: "Deployment", source: "k8s:apps/v1:deployments",
		id: d.Namespace + "/" + d.Name, ns: d.Namespace, name: d.Name, labels: d.Labels,
		replicas: d.Spec.Replicas, ready: d.Status.ReadyReplicas, selector: d.Spec.Selector, template: d.Spec.Template,
	}
}

func statefulSetView(s *appsv1.StatefulSet) workload {
	return workload{
		kind: "apps/v1/StatefulSet", kindName: "StatefulSet", source: "k8s:apps/v1:statefulsets",
		id: s.Namespace + "/" + s.Name, ns: s.Namespace, name: s.Name, labels: s.Labels,
		replicas: s.Spec.Replicas, ready: s.Status.ReadyReplicas, selector: s.Spec.Selector, template: s.Spec.Template,
	}
}

// podSelects reports whether sel selects pod labels. A nil selector selects
// nothing; an empty one selects everything.
func selects(sel *metav1.LabelSelector, lbls map[string]string) bool {
	s, err := metav1.LabelSelectorAsSelector(sel)
	if err != nil {
		return false
	}
	return s.Matches(labels.Set(lbls))
}

func (c *cluster) workloadFacts(w workload, pods []*corev1.Pod, zones map[string]string, pdbs []*policyv1.PodDisruptionBudget, hpas []*autoscalingv2.HorizontalPodAutoscaler) {
	r := c.ref(w.kind, w.id, w.labels)
	replicas := int64(1)
	if w.replicas != nil {
		replicas = int64(*w.replicas)
	}
	c.fact(r, "workload.replicas", replicas, w.source)
	c.fact(r, "workload.ready_replicas", w.ready, w.source)
	names := []string{}
	for _, ct := range w.template.Spec.Containers {
		names = append(names, ct.Name)
		c.containerFacts(r, ct, w.source)
	}
	c.fact(r, "workload.containers", names, w.source)

	keys := []string{}
	for _, t := range w.template.Spec.TopologySpreadConstraints {
		if !slices.Contains(keys, t.TopologyKey) {
			keys = append(keys, t.TopologyKey)
		}
	}
	slices.Sort(keys)
	c.fact(r, "topology.spread_constraints", len(w.template.Spec.TopologySpreadConstraints), w.source)
	c.fact(r, "topology.spread_keys", keys, w.source)
	anti := antiAffinity(w.template.Spec.Affinity)
	c.fact(r, "affinity.pod_anti_affinity", anti != nil && (len(anti.RequiredDuringSchedulingIgnoredDuringExecution) > 0 || len(anti.PreferredDuringSchedulingIgnoredDuringExecution) > 0), w.source)
	c.fact(r, "affinity.pod_anti_affinity_required", anti != nil && len(anti.RequiredDuringSchedulingIgnoredDuringExecution) > 0, w.source)

	nodes, zoneSet, count := map[string]bool{}, map[string]bool{}, 0
	for _, p := range pods {
		if p.Namespace != w.ns || p.Spec.NodeName == "" || terminal(p) || !selects(w.selector, p.Labels) {
			continue
		}
		count++
		nodes[p.Spec.NodeName] = true
		if z := zones[p.Spec.NodeName]; z != "" {
			zoneSet[z] = true
		}
	}
	c.fact(r, "placement.pods", count, srcDerived)
	c.fact(r, "placement.distinct_nodes", len(nodes), srcDerived)
	c.fact(r, "placement.distinct_zones", len(zoneSet), srcDerived)

	covering := []string{}
	for _, p := range pdbs {
		if p.Namespace == w.ns && selects(p.Spec.Selector, w.template.Labels) {
			covering = append(covering, p.Name)
		}
	}
	slices.Sort(covering)
	c.fact(r, "pdb.covered", len(covering) > 0, srcDerived)
	c.fact(r, "pdb.names", covering, srcDerived)
	c.fact(r, "hpa.covered", slices.ContainsFunc(hpas, func(h *autoscalingv2.HorizontalPodAutoscaler) bool {
		t := h.Spec.ScaleTargetRef
		return h.Namespace == w.ns && t.Kind == w.kindName && t.Name == w.name
	}), srcDerived)
}

func antiAffinity(a *corev1.Affinity) *corev1.PodAntiAffinity {
	if a == nil {
		return nil
	}
	return a.PodAntiAffinity
}

func terminal(p *corev1.Pod) bool {
	return p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed
}

func (c *cluster) containerFacts(r contracts.ResourceRef, ct corev1.Container, src string) {
	p := "containers." + ct.Name + "."
	tag, digest := splitImage(ct.Image)
	c.fact(r, p+"image", ct.Image, src)
	c.fact(r, p+"image_tag", nilIfEmpty(tag), src)
	c.fact(r, p+"image_digest", digest, src)
	c.fact(r, p+"liveness_probe", ct.LivenessProbe != nil, src)
	c.fact(r, p+"readiness_probe", ct.ReadinessProbe != nil, src)
	c.fact(r, p+"startup_probe", ct.StartupProbe != nil, src)
	c.fact(r, p+"requests_cpu", quantity(ct.Resources.Requests, corev1.ResourceCPU), src)
	c.fact(r, p+"requests_memory", quantity(ct.Resources.Requests, corev1.ResourceMemory), src)
	c.fact(r, p+"limits_cpu", quantity(ct.Resources.Limits, corev1.ResourceCPU), src)
	c.fact(r, p+"limits_memory", quantity(ct.Resources.Limits, corev1.ResourceMemory), src)
}

func quantity(l corev1.ResourceList, name corev1.ResourceName) any {
	q, ok := l[name]
	if !ok {
		return nil
	}
	return q.String()
}

// splitImage returns the tag of an image reference ("latest" when there is
// neither a tag nor a digest, "" when pinned by digest only) and whether the
// reference carries a digest.
func splitImage(image string) (tag string, digest bool) {
	name, _, digest := strings.Cut(image, "@")
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		return name[i+1:], digest
	}
	if digest {
		return "", true
	}
	return "latest", false
}

func (c *cluster) pdbFacts(p *policyv1.PodDisruptionBudget, deployments []*appsv1.Deployment, statefulSets []*appsv1.StatefulSet) {
	r := c.ref("policy/v1/PodDisruptionBudget", p.Namespace+"/"+p.Name, p.Labels)
	const src = "k8s:policy/v1:poddisruptionbudgets"
	c.fact(r, "pdb.min_available", intOrString(p.Spec.MinAvailable), src)
	c.fact(r, "pdb.max_unavailable", intOrString(p.Spec.MaxUnavailable), src)
	c.fact(r, "pdb.disruptions_allowed", p.Status.DisruptionsAllowed, src)
	selected := []string{}
	for _, d := range deployments {
		if d.Namespace == p.Namespace && selects(p.Spec.Selector, d.Spec.Template.Labels) {
			selected = append(selected, "Deployment/"+d.Name)
		}
	}
	for _, s := range statefulSets {
		if s.Namespace == p.Namespace && selects(p.Spec.Selector, s.Spec.Template.Labels) {
			selected = append(selected, "StatefulSet/"+s.Name)
		}
	}
	slices.Sort(selected)
	c.fact(r, "pdb.selected_workloads", selected, src)
}

func (c *cluster) hpaFacts(h *autoscalingv2.HorizontalPodAutoscaler) {
	r := c.ref("autoscaling/v2/HorizontalPodAutoscaler", h.Namespace+"/"+h.Name, h.Labels)
	const src = "k8s:autoscaling/v2:horizontalpodautoscalers"
	minReplicas := int64(1)
	if h.Spec.MinReplicas != nil {
		minReplicas = int64(*h.Spec.MinReplicas)
	}
	c.fact(r, "hpa.min_replicas", minReplicas, src)
	c.fact(r, "hpa.max_replicas", h.Spec.MaxReplicas, src)
	c.fact(r, "hpa.target", h.Spec.ScaleTargetRef.Kind+"/"+h.Spec.ScaleTargetRef.Name, src)
}

func intOrString(v *intstr.IntOrString) any {
	if v == nil {
		return nil
	}
	return v.String()
}
