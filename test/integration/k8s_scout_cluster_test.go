//go:build integration

package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/k3s"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	k8sfixtures "github.com/Silkenmeerkat/timmy/test/fixtures/k8s"
	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

// k3sImage is pinned so the integration run is reproducible.
const k3sImage = "rancher/k3s:v1.31.2-k3s1"

var unschedulable = map[string]string{"timmy.test/never": "schedulable"}

// k3sCluster is a throwaway single-node k3s with fixture manifests applied.
type k3sCluster struct {
	kubeconfig string // path of a kubeconfig file for the container
	context    string // its current context
	kube       kubernetes.Interface
	dyn        dynamic.Interface
}

func startK3s(t *testing.T) *k3sCluster {
	t.Helper()
	harness.RequireDocker(t)
	ctx := context.Background()
	c, err := k3s.Run(ctx, k3sImage)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("starting k3s: %v", err)
	}
	raw, err := c.GetKubeConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cc, err := clientcmd.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := clientcmd.NewDefaultClientConfig(*cc, nil).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	kube, err := kubernetes.NewForConfig(rc)
	if err != nil {
		t.Fatal(err)
	}
	dyn, err := dynamic.NewForConfig(rc)
	if err != nil {
		t.Fatal(err)
	}
	return &k3sCluster{kubeconfig: path, context: cc.CurrentContext, kube: kube, dyn: dyn}
}

// apply creates every typed fixture object of a cluster from test code. Differences
// from the recorded fixtures, all invisible to the scout's facts:
//   - pending fixture pods (no nodeName) get an unsatisfiable nodeSelector;
//   - terminal pods are skipped (the API server ignores status on create, so
//     a "Succeeded" pod would become a live Pending one);
//   - workload pod templates get an unsatisfiable nodeSelector, so the real
//     controllers' pods stay unscheduled and only the fixture pods (bound to
//     fixture nodes through spec.nodeName) count as placed.
func (k *k3sCluster) apply(t *testing.T, cluster string) {
	t.Helper()
	set, err := k8sfixtures.Load(cluster)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, o := range set.Typed {
		u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
		if err != nil {
			t.Fatal(err)
		}
		obj := &unstructured.Unstructured{Object: u}
		unstructured.RemoveNestedField(obj.Object, "status")
		switch obj.GetKind() {
		case "Pod":
			if p := o.(*corev1.Pod); p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
				continue
			}
			k.waitForServiceAccount(t, obj.GetNamespace())
			if nodeName, _, _ := unstructured.NestedString(obj.Object, "spec", "nodeName"); nodeName == "" {
				// pending fixture pod: keep the real scheduler from placing it
				if err := unstructured.SetNestedStringMap(obj.Object, unschedulable, "spec", "nodeSelector"); err != nil {
					t.Fatal(err)
				}
			}
		case "Deployment", "StatefulSet":
			if err := unstructured.SetNestedStringMap(obj.Object, unschedulable, "spec", "template", "spec", "nodeSelector"); err != nil {
				t.Fatal(err)
			}
		}
		k.create(ctx, t, obj)
	}
}

// applyCustom installs the cert-manager CRD and creates the cluster's
// Certificates.
func (k *k3sCluster) applyCustom(t *testing.T, cluster string) {
	t.Helper()
	set, err := k8sfixtures.Load(cluster)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	k.installCertificateCRD(ctx, t)
	for _, c := range set.Custom {
		k.createRetrying(ctx, t, c)
	}
}

func (k *k3sCluster) create(ctx context.Context, t *testing.T, obj *unstructured.Unstructured) {
	t.Helper()
	gvr, _ := meta.UnsafeGuessKindToResource(obj.GroupVersionKind())
	var ri dynamic.ResourceInterface = k.dyn.Resource(gvr)
	if ns := obj.GetNamespace(); ns != "" {
		ri = k.dyn.Resource(gvr).Namespace(ns)
	}
	if _, err := ri.Create(ctx, obj, metav1.CreateOptions{}); err != nil {
		t.Fatalf("creating %s %s/%s: %v", obj.GetKind(), obj.GetNamespace(), obj.GetName(), err)
	}
}

func (k *k3sCluster) createRetrying(ctx context.Context, t *testing.T, obj *unstructured.Unstructured) {
	t.Helper()
	gvr, _ := meta.UnsafeGuessKindToResource(obj.GroupVersionKind())
	eventually(t, "creating "+obj.GetKind(), func() error {
		_, err := k.dyn.Resource(gvr).Namespace(obj.GetNamespace()).Create(ctx, obj.DeepCopy(), metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return nil
		}
		return err
	})
}

func (k *k3sCluster) waitForServiceAccount(t *testing.T, ns string) {
	t.Helper()
	eventually(t, "default service account in "+ns, func() error {
		_, err := k.kube.CoreV1().ServiceAccounts(ns).Get(context.Background(), "default", metav1.GetOptions{})
		return err
	})
}

// installCertificateCRD registers a minimal cert-manager Certificate CRD
// (no status subresource, so status survives create).
func (k *k3sCluster) installCertificateCRD(ctx context.Context, t *testing.T) {
	t.Helper()
	crd := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata":   map[string]any{"name": "certificates.cert-manager.io"},
		"spec": map[string]any{
			"group": "cert-manager.io",
			"scope": "Namespaced",
			"names": map[string]any{"kind": "Certificate", "listKind": "CertificateList", "plural": "certificates", "singular": "certificate"},
			"versions": []any{map[string]any{
				"name": "v1", "served": true, "storage": true,
				"schema": map[string]any{"openAPIV3Schema": map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}},
			}},
		},
	}}
	gvr := schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}
	if _, err := k.dyn.Resource(gvr).Create(ctx, crd, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, f func() error) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		err := f()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %v", what, err)
		}
		time.Sleep(time.Second)
	}
}
