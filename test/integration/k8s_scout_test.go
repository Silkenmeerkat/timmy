//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	_ "github.com/Silkenmeerkat/timmy/internal/scouts/k8s"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

// scanK8s runs the registered k8s scout, built from config as timmy scan will,
// against the cluster's kubeconfig and indexes the facts.
func scanK8s(t *testing.T, k *k3sCluster, envs map[string]config.Environment) (*contracts.FactIndex, *audit.Recorder) {
	t.Helper()
	cfg := config.Default()
	cfg.Scouts.K8s = config.K8sScout{Enabled: true, Kubeconfig: k.kubeconfig}
	cfg.Environments = envs
	rec := &audit.Recorder{}
	factory, ok := scout.Lookup("k8s")
	if !ok {
		t.Fatal("k8s scout not registered")
	}
	s, err := factory(cfg, scout.Env{Clock: contracts.FixedClock(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)), Audit: rec})
	if err != nil {
		t.Fatal(err)
	}
	ix := contracts.NewFactIndex()
	if err := s.Collect(context.Background(), ix.Add); err != nil {
		t.Fatalf("collect: %v", err)
	}
	return ix, rec
}

func wantValue(t *testing.T, ix *contracts.FactIndex, id, key string, want any) {
	t.Helper()
	f, ok := factByIDKey(ix, id, key)
	if !ok {
		t.Errorf("%s: no fact %q", id, key)
		return
	}
	if diff := cmp.Diff(want, f.Value); diff != "" {
		t.Errorf("%s %s (-want +got):\n%s", id, key, diff)
	}
}

func strs(v ...string) []any {
	out := make([]any, len(v))
	for i, s := range v {
		out[i] = s
	}
	return out
}

func TestK8sScoutAgainstK3s(t *testing.T) {
	k := startK3s(t)
	k.apply(t, "good-cluster")
	k.apply(t, "bad-cluster")
	ix, rec := scanK8s(t, k, map[string]config.Environment{"production": {K8sContexts: []string{k.context}}})

	t.Run("good cluster is spread, probed and protected", func(t *testing.T) {
		wantValue(t, ix, "shop/web", "workload.replicas", float64(3))
		wantValue(t, ix, "shop/web", "containers.app.image_tag", "1.27.1")
		wantValue(t, ix, "shop/web", "containers.app.liveness_probe", true)
		wantValue(t, ix, "shop/web", "containers.app.limits_memory", "256Mi")
		wantValue(t, ix, "shop/web", "topology.spread_keys", strs("kubernetes.io/hostname", "topology.kubernetes.io/zone"))
		wantValue(t, ix, "shop/web", "placement.pods", float64(3))
		wantValue(t, ix, "shop/web", "placement.distinct_nodes", float64(3))
		wantValue(t, ix, "shop/web", "placement.distinct_zones", float64(3))
		wantValue(t, ix, "shop/web", "pdb.covered", true)
		wantValue(t, ix, "shop/web", "hpa.covered", true)
		wantValue(t, ix, "shop/db", "placement.distinct_zones", float64(3))
		wantValue(t, ix, "shop/db", "affinity.pod_anti_affinity_required", true)
		wantValue(t, ix, "shop/db", "containers.exporter.image_digest", true)
	})

	t.Run("bad cluster is piled onto one node without protection", func(t *testing.T) {
		wantValue(t, ix, "legacy/api", "containers.api.image_tag", "latest")
		wantValue(t, ix, "legacy/api", "containers.api.readiness_probe", false)
		wantValue(t, ix, "legacy/api", "containers.api.requests_cpu", nil)
		wantValue(t, ix, "legacy/worker", "placement.distinct_nodes", float64(2))
		wantValue(t, ix, "legacy/worker", "placement.distinct_zones", float64(1))
		wantValue(t, ix, "legacy/worker", "pdb.covered", false)
		wantValue(t, ix, "legacy/api", "placement.distinct_nodes", float64(1))
	})

	t.Run("nodes, services and ingresses", func(t *testing.T) {
		wantValue(t, ix, "node-b", "node.zone", "zone-b")
		wantValue(t, ix, "node-2", "node.zone", nil)
		wantValue(t, ix, "shop/web-1", "pod.zone", "zone-b")
		wantValue(t, ix, "legacy/api", "service.type", "LoadBalancer")
		wantValue(t, ix, "shop/web", "ingress.tls", true)
		wantValue(t, ix, "legacy/api", "ingress.tls", false)
		wantValue(t, ix, "shop/web", "pdb.min_available", "2")
	})

	t.Run("environment comes from the configured context", func(t *testing.T) {
		f, _ := factByIDKey(ix, "shop/web", "workload.replicas")
		if f.Resource.Environment != "production" || f.Resource.Account != k.context {
			t.Errorf("resource = %+v, want environment production and account %q", f.Resource, k.context)
		}
	})

	t.Run("an absent cert-manager CRD is silent", func(t *testing.T) {
		if got := ix.ByKind("cert-manager.io/v1/Certificate"); len(got) != 0 {
			t.Errorf("certificates found without the CRD: %v", got)
		}
		if got := rec.Kinds(); len(got) != 0 {
			t.Errorf("audit events = %v, want none", got)
		}
	})

	t.Run("certificates are read once the CRD exists", func(t *testing.T) {
		k.applyCustom(t, "good-cluster")
		k.applyCustom(t, "bad-cluster")
		with, _ := scanK8s(t, k, nil)
		wantValue(t, with, "shop/web-tls", "certificate.not_after", "2027-03-01T00:00:00Z")
		wantValue(t, with, "shop/web-tls", "certificate.dns_names", strs("shop.example.com"))
		wantValue(t, with, "legacy/api-tls", "certificate.not_after", "2020-01-01T00:00:00Z")
	})
}
