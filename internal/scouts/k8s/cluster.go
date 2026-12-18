package k8s

import (
	"context"
	"errors"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/pager"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const zoneLabel = "topology.kubernetes.io/zone"

// cluster is the state of one collection pass over one kube context.
type cluster struct {
	scout   *Scout
	clients Clients
	emit    func(contracts.Fact)
	errs    []error
}

func (c *cluster) collect(ctx context.Context) error {
	nodes := listAll[*corev1.Node](ctx, c, "nodes", func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return c.clients.Kube.CoreV1().Nodes().List(ctx, o)
	})
	pods := listAll[*corev1.Pod](ctx, c, "pods", func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return c.clients.Kube.CoreV1().Pods(metav1.NamespaceAll).List(ctx, o)
	})
	deployments := listAll[*appsv1.Deployment](ctx, c, "deployments", func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return c.clients.Kube.AppsV1().Deployments(metav1.NamespaceAll).List(ctx, o)
	})
	statefulSets := listAll[*appsv1.StatefulSet](ctx, c, "statefulsets", func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return c.clients.Kube.AppsV1().StatefulSets(metav1.NamespaceAll).List(ctx, o)
	})
	pdbs := listAll[*policyv1.PodDisruptionBudget](ctx, c, "poddisruptionbudgets", func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return c.clients.Kube.PolicyV1().PodDisruptionBudgets(metav1.NamespaceAll).List(ctx, o)
	})
	hpas := listAll[*autoscalingv2.HorizontalPodAutoscaler](ctx, c, "horizontalpodautoscalers", func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return c.clients.Kube.AutoscalingV2().HorizontalPodAutoscalers(metav1.NamespaceAll).List(ctx, o)
	})
	services := listAll[*corev1.Service](ctx, c, "services", func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return c.clients.Kube.CoreV1().Services(metav1.NamespaceAll).List(ctx, o)
	})
	ingresses := listAll[*networkingv1.Ingress](ctx, c, "ingresses", func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return c.clients.Kube.NetworkingV1().Ingresses(metav1.NamespaceAll).List(ctx, o)
	})
	certs := c.certificates(ctx)
	zones := map[string]string{}
	for _, n := range nodes {
		zones[n.Name] = n.Labels[zoneLabel]
	}
	for _, n := range nodes {
		c.nodeFacts(n)
	}
	for _, p := range pods {
		c.podFacts(p, zones)
	}
	for _, d := range deployments {
		c.workloadFacts(deploymentView(d), pods, zones, pdbs, hpas)
	}
	for _, s := range statefulSets {
		c.workloadFacts(statefulSetView(s), pods, zones, pdbs, hpas)
	}
	for _, p := range pdbs {
		c.pdbFacts(p, deployments, statefulSets)
	}
	for _, h := range hpas {
		c.hpaFacts(h)
	}
	for _, s := range services {
		c.serviceFacts(s, pods)
	}
	for _, i := range ingresses {
		c.ingressFacts(i)
	}
	for _, u := range certs {
		c.certificateFacts(u)
	}
	return errors.Join(c.errs...)
}

// listAll lists every item of a resource, following continue tokens. A
// forbidden list is audited as a permission gap; other errors are recorded.
func listAll[T runtime.Object](ctx context.Context, c *cluster, resource string, list func(context.Context, metav1.ListOptions) (runtime.Object, error)) []T {
	var out []T
	p := pager.New(pager.ListPageFunc(list))
	err := p.EachListItem(ctx, metav1.ListOptions{}, func(o runtime.Object) error {
		out = append(out, o.(T))
		return nil
	})
	if apierrors.IsForbidden(err) {
		c.permissionGap(resource)
		return nil
	}
	if err != nil {
		c.errs = append(c.errs, fmt.Errorf("listing %s: %w", resource, err))
	}
	return out
}

func (c *cluster) permissionGap(resource string) {
	_ = c.scout.audit.Audit(contracts.AuditEvent{
		At:   c.scout.clock.Now(),
		Kind: "scout.permission_gap",
		Payload: map[string]any{
			"scout":    Name,
			"context":  c.clients.Context,
			"resource": resource,
		},
	})
}

// ref builds the ResourceRef for an object. The environment comes from the
// config's context mapping, falling back to the object's "env" label.
func (c *cluster) ref(kind, id string, labels map[string]string) contracts.ResourceRef {
	env, _, ok := c.scout.cfg.EnvironmentForK8sContext(c.clients.Context)
	if !ok {
		env = labels["env"]
	}
	return contracts.ResourceRef{
		Provider:    contracts.ProviderK8s,
		Kind:        kind,
		ID:          id,
		Account:     c.clients.Context,
		Environment: env,
		Tags:        labels,
	}
}

// fact emits one Fact; the first invalid fact is recorded as an error and
// later ones are dropped so one bad clock does not flood the error list.
func (c *cluster) fact(r contracts.ResourceRef, key string, value any, source string) {
	if len(c.errs) > 0 && errors.Is(c.errs[len(c.errs)-1], errInvalidFact) {
		return
	}
	f, err := contracts.NewFact(r, key, value, source, c.scout.clock.Now())
	if err != nil {
		c.errs = append(c.errs, fmt.Errorf("%w: %w", errInvalidFact, err))
		return
	}
	c.emit(f)
}

var errInvalidFact = errors.New("invalid fact")

func (c *cluster) nodeFacts(n *corev1.Node) {
	r := c.ref("v1/Node", n.Name, n.Labels)
	const src = "k8s:v1:nodes"
	c.fact(r, "node.zone", nilIfEmpty(n.Labels[zoneLabel]), src)
	c.fact(r, "node.ready", nodeReady(n), src)
}

func (c *cluster) podFacts(p *corev1.Pod, zones map[string]string) {
	r := c.ref("v1/Pod", p.Namespace+"/"+p.Name, p.Labels)
	const src = "k8s:v1:pods"
	c.fact(r, "pod.node", nilIfEmpty(p.Spec.NodeName), src)
	c.fact(r, "pod.zone", nilIfEmpty(zones[p.Spec.NodeName]), src)
	c.fact(r, "pod.phase", string(p.Status.Phase), src)
}

func nodeReady(n *corev1.Node) bool {
	for _, cond := range n.Status.Conditions {
		if cond.Type == corev1.NodeReady {
			return cond.Status == corev1.ConditionTrue
		}
	}
	return false
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

var certificateGVR = schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}
