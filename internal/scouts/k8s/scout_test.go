package k8s

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

func TestRegisteredAsK8s(t *testing.T) {
	f, ok := scout.Lookup("k8s")
	if !ok {
		t.Fatal("scout k8s is not registered")
	}
	// A factory call must not touch the network or a kubeconfig.
	s, err := f(config.Default(), scout.Env{Clock: contracts.FixedClock(fixedNow)})
	if err != nil {
		t.Fatal(err)
	}
	if s.Name() != "k8s" {
		t.Errorf("Name() = %q, want k8s", s.Name())
	}
}

func TestNodesCarryZoneAndReadiness(t *testing.T) {
	got := newRig(t, "good-cluster").mustCollect(t)
	checkFacts(t, got, []factCase{
		{"v1/Node", "node-a", "node.zone", "zone-a"},
		{"v1/Node", "node-b", "node.zone", "zone-b"},
		{"v1/Node", "node-a", "node.ready", true},
	})
	bad := newRig(t, "bad-cluster").mustCollect(t)
	checkFacts(t, bad, []factCase{
		{"v1/Node", "node-2", "node.zone", nil},
		{"v1/Node", "node-2", "node.ready", false},
	})
}

func TestPodsRecordPlacementAndZone(t *testing.T) {
	got := newRig(t, "good-cluster").mustCollect(t)
	checkFacts(t, got, []factCase{
		{"v1/Pod", "shop/web-1", "pod.node", "node-b"},
		{"v1/Pod", "shop/web-1", "pod.zone", "zone-b"},
		{"v1/Pod", "shop/web-1", "pod.phase", "Running"},
	})
	bad := newRig(t, "bad-cluster").mustCollect(t)
	checkFacts(t, bad, []factCase{
		{"v1/Pod", "legacy/worker-2", "pod.zone", nil},
		{"v1/Pod", "legacy/worker-3", "pod.node", nil},
		{"v1/Pod", "legacy/worker-3", "pod.phase", "Pending"},
	})
}

func TestFactsUseResourceRefConventions(t *testing.T) {
	r := newRig(t, "good-cluster")
	r.cfg.Environments = map[string]config.Environment{"production": {K8sContexts: []string{"kind-test"}}}
	got := r.mustCollect(t)
	f, ok := got.find("shop/web-0", "pod.node")
	if !ok {
		t.Fatal("no pod fact")
	}
	want := contracts.ResourceRef{
		Provider:    contracts.ProviderK8s,
		Kind:        "v1/Pod",
		ID:          "shop/web-0",
		Account:     "kind-test",
		Environment: "production",
		Tags:        map[string]string{"app": "web"},
	}
	if diff := cmp.Diff(want, f.Resource); diff != "" {
		t.Errorf("resource mismatch (-want +got):\n%s", diff)
	}
	if f.Source != "k8s:v1:pods" {
		t.Errorf("Source = %q, want k8s:v1:pods", f.Source)
	}
	if !f.CollectedAt.Equal(fixedNow) {
		t.Errorf("CollectedAt = %v, want %v", f.CollectedAt, fixedNow)
	}
}

func TestEnvironmentComesFromContextThenEnvLabel(t *testing.T) {
	// The api Pod in the bad cluster has no env label, but its labels are
	// the only source besides the context mapping: use the node (labelled
	// below) to prove the label fallback.
	r := newRig(t, "bad-cluster")
	node, err := r.kube.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	node.Labels["env"] = "staging"
	if _, err := r.kube.CoreV1().Nodes().Update(context.Background(), node, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	got := r.mustCollect(t)
	if f, _ := got.find("node-1", "node.zone"); f.Resource.Environment != "staging" {
		t.Errorf("unmapped context: environment = %q, want label value staging", f.Resource.Environment)
	}
	if f, _ := got.find("node-2", "node.zone"); f.Resource.Environment != "" {
		t.Errorf("no mapping and no label: environment = %q, want empty", f.Resource.Environment)
	}

	r.cfg.Environments = map[string]config.Environment{"prod": {K8sContexts: []string{"kind-test"}}}
	f, _ := r.mustCollect(t).find("node-1", "node.zone")
	if f.Resource.Environment != "prod" {
		t.Errorf("mapped context must beat the label: environment = %q, want prod", f.Resource.Environment)
	}
}

func TestForbiddenListIsAPermissionGapNotAnError(t *testing.T) {
	r := newRig(t, "good-cluster")
	r.kube.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("no"))
	})
	got, err := r.collect()
	if err != nil {
		t.Fatalf("a permission gap must not fail the scan: %v", err)
	}
	if len(got.ofKind("v1/Pod")) != 0 {
		t.Error("pod facts emitted despite forbidden list")
	}
	if len(got.ofKind("v1/Node")) == 0 {
		t.Error("other resources must still be collected")
	}
	events := r.audit.Events()
	if len(events) != 1 || events[0].Kind != "scout.permission_gap" {
		t.Fatalf("audit events = %+v, want one scout.permission_gap", events)
	}
	wantPayload := map[string]any{"scout": "k8s", "context": "kind-test", "resource": "pods"}
	if diff := cmp.Diff(wantPayload, events[0].Payload); diff != "" {
		t.Errorf("payload mismatch (-want +got):\n%s", diff)
	}
	if !events[0].At.Equal(fixedNow) {
		t.Errorf("audit time = %v, want the injected clock %v", events[0].At, fixedNow)
	}
}

func TestOtherListErrorsAreReturnedButCollectionContinues(t *testing.T) {
	r := newRig(t, "good-cluster")
	r.kube.PrependReactor("list", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("boom")
	})
	got, err := r.collect()
	if err == nil || !strings.Contains(err.Error(), "nodes") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want it to name the nodes list and boom", err)
	}
	if len(got.ofKind("v1/Pod")) == 0 {
		t.Error("collection must continue after a failed list")
	}
	if len(r.audit.Events()) != 0 {
		t.Error("a non-permission error must not be audited as a permission gap")
	}
}

func TestListsArePaginated(t *testing.T) {
	r := newRig(t, "good-cluster")
	var calls []string
	r.kube.PrependReactor("list", "nodes", func(a k8stesting.Action) (bool, runtime.Object, error) {
		opts := a.(k8stesting.ListActionImpl).ListOptions
		calls = append(calls, opts.Continue)
		if opts.Continue == "" {
			return true, &corev1.NodeList{
				ListMeta: metav1.ListMeta{Continue: "page2"},
				Items:    []corev1.Node{{ObjectMeta: metav1.ObjectMeta{Name: "first"}}},
			}, nil
		}
		return true, &corev1.NodeList{Items: []corev1.Node{{ObjectMeta: metav1.ObjectMeta{Name: "second"}}}}, nil
	})
	got := r.mustCollect(t)
	if diff := cmp.Diff([]string{"", "page2"}, calls); diff != "" {
		t.Errorf("continue tokens (-want +got):\n%s", diff)
	}
	for _, id := range []string{"first", "second"} {
		if _, ok := got.find(id, "node.ready"); !ok {
			t.Errorf("node %q from a paged list is missing", id)
		}
	}
}

func TestEveryConfiguredContextIsCollected(t *testing.T) {
	r := newRig(t, "good-cluster")
	r.cfg.Scouts.K8s.Contexts = []string{"east", "west"}
	r.cfg.Scouts.K8s.Kubeconfig = "/some/kubeconfig"
	var gotKubeconfigs []string
	s := newScout(r.cfg, scout.Env{Clock: r.clock, Audit: r.audit}, func(kc, c string) (Clients, error) {
		gotKubeconfigs = append(gotKubeconfigs, kc)
		return r.connector(kc, c)
	})
	accounts := map[string]bool{}
	err := s.Collect(context.Background(), func(f contracts.Fact) { accounts[f.Resource.Account] = true })
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string]bool{"east": true, "west": true}, accounts); diff != "" {
		t.Errorf("contexts seen on facts (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"/some/kubeconfig", "/some/kubeconfig"}, gotKubeconfigs); diff != "" {
		t.Errorf("kubeconfig passed to connector (-want +got):\n%s", diff)
	}
}

func TestNoContextsConfiguredUsesTheDefaultContext(t *testing.T) {
	r := newRig(t, "good-cluster")
	r.cfg.Scouts.K8s.Contexts = nil
	r.mustCollect(t)
	if diff := cmp.Diff([]string{""}, r.asked); diff != "" {
		t.Errorf("connector contexts (-want +got):\n%s", diff)
	}
}

func TestConnectFailureIsReportedAndOtherContextsStillRun(t *testing.T) {
	r := newRig(t, "good-cluster")
	r.cfg.Scouts.K8s.Contexts = []string{"broken", "fine"}
	s := newScout(r.cfg, scout.Env{Clock: r.clock, Audit: r.audit}, func(kc, c string) (Clients, error) {
		if c == "broken" {
			return Clients{}, errors.New("no such context")
		}
		return r.connector(kc, c)
	})
	n := 0
	err := s.Collect(context.Background(), func(contracts.Fact) { n++ })
	if err == nil || !strings.Contains(err.Error(), `"broken"`) || !strings.Contains(err.Error(), "no such context") {
		t.Fatalf("err = %v, want it to name the broken context", err)
	}
	if n == 0 {
		t.Error("the working context must still be collected")
	}
}

func TestInvalidFactsSurfaceAsErrors(t *testing.T) {
	r := newRig(t, "good-cluster")
	r.clock = contracts.FixedClock(time.Time{}) // NewFact rejects a zero collection time
	got, err := r.collect()
	if err == nil || !strings.Contains(err.Error(), "collected_at") {
		t.Fatalf("err = %v, want a collected_at validation error", err)
	}
	if len(got) != 0 {
		t.Errorf("emitted %d facts despite invalid clock", len(got))
	}
}

func TestCancelledContextStopsCollection(t *testing.T) {
	r := newRig(t, "good-cluster")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := r.scout().Collect(ctx, func(contracts.Fact) {})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
