package k8s

import (
	"context"
	"errors"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"
)

func TestServiceAndIngressFacts(t *testing.T) {
	good := newRig(t, "good-cluster").mustCollect(t)
	const svc, ing = "v1/Service", "networking.k8s.io/v1/Ingress"
	checkFacts(t, good, []factCase{
		{svc, "shop/web", "service.type", "ClusterIP"},
		{svc, "shop/web", "service.selector", []string{"app=web"}},
		// web-old is Succeeded and not counted.
		{svc, "shop/web", "service.selected_pods", 3},
		{ing, "shop/web", "ingress.class", "nginx"},
		{ing, "shop/web", "ingress.hosts", []string{"shop.example.com"}},
		{ing, "shop/web", "ingress.tls", true},
		{ing, "shop/web", "ingress.tls_hosts", []string{"shop.example.com"}},
	})
	bad := newRig(t, "bad-cluster").mustCollect(t)
	checkFacts(t, bad, []factCase{
		{svc, "legacy/api", "service.type", "LoadBalancer"},
		{svc, "legacy/api", "service.selector", []string{"app=nothing-here"}},
		{svc, "legacy/api", "service.selected_pods", 0},
		{ing, "legacy/api", "ingress.class", nil},
		{ing, "legacy/api", "ingress.tls", false},
		{ing, "legacy/api", "ingress.tls_hosts", []string{}},
	})
}

func TestServiceWithoutSelectorSelectsNothing(t *testing.T) {
	r := newRig(t, "good-cluster")
	svc, err := r.kube.CoreV1().Services("shop").Get(context.Background(), "web", metaGet)
	if err != nil {
		t.Fatal(err)
	}
	svc.Spec.Selector = nil
	if _, err := r.kube.CoreV1().Services("shop").Update(context.Background(), svc, metaUpdate); err != nil {
		t.Fatal(err)
	}
	checkFacts(t, r.mustCollect(t), []factCase{
		{"v1/Service", "shop/web", "service.selector", []string{}},
		{"v1/Service", "shop/web", "service.selected_pods", 0},
	})
}

func TestCertificateFacts(t *testing.T) {
	const c = "cert-manager.io/v1/Certificate"
	good := newRig(t, "good-cluster").mustCollect(t)
	checkFacts(t, good, []factCase{
		{c, "shop/web-tls", "certificate.secret_name", "web-tls"},
		{c, "shop/web-tls", "certificate.dns_names", []string{"shop.example.com"}},
		{c, "shop/web-tls", "certificate.not_after", "2027-03-01T00:00:00Z"},
		{c, "shop/web-tls", "certificate.renewal_time", "2027-01-30T00:00:00Z"},
		{c, "shop/web-tls", "certificate.ready", true},
	})
	if f, _ := good.find("shop/web-tls", "certificate.ready"); f.Source != "k8s:cert-manager.io/v1:certificates" {
		t.Errorf("Source = %q", f.Source)
	}
	bad := newRig(t, "bad-cluster").mustCollect(t)
	checkFacts(t, bad, []factCase{
		{c, "legacy/api-tls", "certificate.not_after", "2020-01-01T00:00:00Z"},
		{c, "legacy/api-tls", "certificate.renewal_time", nil},
		{c, "legacy/api-tls", "certificate.ready", false},
	})
}

func TestMissingCertManagerCRDIsNotAnError(t *testing.T) {
	r := newRig(t, "good-cluster")
	r.dyn.PrependReactor("list", "certificates", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewNotFound(schema.GroupResource{Group: "cert-manager.io", Resource: "certificates"}, "")
	})
	got, err := r.collect()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.ofKind("cert-manager.io/v1/Certificate")); n != 0 {
		t.Errorf("%d certificate facts despite missing CRD", n)
	}
	if len(r.audit.Events()) != 0 {
		t.Error("an absent CRD is not a permission gap")
	}
}

func TestForbiddenCertificatesAreAPermissionGap(t *testing.T) {
	r := newRig(t, "good-cluster")
	r.dyn.PrependReactor("list", "certificates", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "certificates"}, "", errors.New("no"))
	})
	if _, err := r.collect(); err != nil {
		t.Fatal(err)
	}
	ev := r.audit.Events()
	if len(ev) != 1 || ev[0].Payload["resource"] != "certificates" {
		t.Fatalf("events = %+v", ev)
	}
}
