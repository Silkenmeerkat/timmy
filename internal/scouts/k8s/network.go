package k8s

import (
	"context"
	"fmt"
	"slices"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/pager"
)

func (c *cluster) serviceFacts(s *corev1.Service, pods []*corev1.Pod) {
	r := c.ref("v1/Service", s.Namespace+"/"+s.Name, s.Labels)
	const src = "k8s:v1:services"
	selector := []string{}
	for k, v := range s.Spec.Selector {
		selector = append(selector, k+"="+v)
	}
	slices.Sort(selector)
	selected := 0
	// A service without a selector selects no pods (its endpoints are managed by hand).
	if len(s.Spec.Selector) > 0 {
		sel := labels.SelectorFromSet(s.Spec.Selector)
		for _, p := range pods {
			if p.Namespace == s.Namespace && !terminal(p) && sel.Matches(labels.Set(p.Labels)) {
				selected++
			}
		}
	}
	c.fact(r, "service.type", string(s.Spec.Type), src)
	c.fact(r, "service.selector", selector, src)
	c.fact(r, "service.selected_pods", selected, src)
}

func (c *cluster) ingressFacts(i *networkingv1.Ingress) {
	r := c.ref("networking.k8s.io/v1/Ingress", i.Namespace+"/"+i.Name, i.Labels)
	const src = "k8s:networking.k8s.io/v1:ingresses"
	var class any
	if i.Spec.IngressClassName != nil {
		class = *i.Spec.IngressClassName
	}
	hosts, tlsHosts := []string{}, []string{}
	for _, rule := range i.Spec.Rules {
		if rule.Host != "" {
			hosts = append(hosts, rule.Host)
		}
	}
	for _, t := range i.Spec.TLS {
		tlsHosts = append(tlsHosts, t.Hosts...)
	}
	slices.Sort(hosts)
	slices.Sort(tlsHosts)
	c.fact(r, "ingress.class", class, src)
	c.fact(r, "ingress.hosts", hosts, src)
	c.fact(r, "ingress.tls", len(i.Spec.TLS) > 0, src)
	c.fact(r, "ingress.tls_hosts", tlsHosts, src)
}

// certificates lists cert-manager Certificates. A missing CRD (NotFound) is
// not an error: the cluster simply does not run cert-manager.
func (c *cluster) certificates(ctx context.Context) []*unstructured.Unstructured {
	var out []*unstructured.Unstructured
	p := pager.New(pager.ListPageFunc(func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return c.clients.Dynamic.Resource(certificateGVR).Namespace(metav1.NamespaceAll).List(ctx, o)
	}))
	err := p.EachListItem(ctx, metav1.ListOptions{}, func(o runtime.Object) error {
		out = append(out, o.(*unstructured.Unstructured))
		return nil
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if apierrors.IsForbidden(err) {
		c.permissionGap("certificates")
		return nil
	}
	if err != nil {
		c.errs = append(c.errs, fmt.Errorf("listing certificates: %w", err))
	}
	return out
}

func (c *cluster) certificateFacts(u *unstructured.Unstructured) {
	r := c.ref("cert-manager.io/v1/Certificate", u.GetNamespace()+"/"+u.GetName(), u.GetLabels())
	const src = "k8s:cert-manager.io/v1:certificates"
	secret, _, _ := unstructured.NestedString(u.Object, "spec", "secretName")
	dns, _, _ := unstructured.NestedStringSlice(u.Object, "spec", "dnsNames")
	notAfter, _, _ := unstructured.NestedString(u.Object, "status", "notAfter")
	renewal, _, _ := unstructured.NestedString(u.Object, "status", "renewalTime")
	conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	ready := false
	for _, cond := range conds {
		m, _ := cond.(map[string]any)
		if m["type"] == "Ready" {
			ready = m["status"] == "True"
		}
	}
	slices.Sort(dns)
	c.fact(r, "certificate.secret_name", nilIfEmpty(secret), src)
	c.fact(r, "certificate.dns_names", append([]string{}, dns...), src)
	c.fact(r, "certificate.not_after", nilIfEmpty(notAfter), src)
	c.fact(r, "certificate.renewal_time", nilIfEmpty(renewal), src)
	c.fact(r, "certificate.ready", ready, src)
}
