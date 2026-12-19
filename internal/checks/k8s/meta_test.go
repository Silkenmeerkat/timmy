package k8s

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// personaTags is the tag vocabulary from docs/PLAN.md and the persona lines.
var personaTags = []string{"backup", "availability", "observability", "security", "data", "network", "certificates", "scaling", "capacity", "config", "kubernetes", "iam"}

func TestPackRegistersTenChecks(t *testing.T) {
	want := []struct {
		id   string
		sev  contracts.Severity
		hint string
	}{
		{"k8s.cert.expiring", contracts.SeverityHigh, ""},
		{"k8s.workload.latest_tag", contracts.SeverityLow, ""},
		{"k8s.workload.no_hpa", contracts.SeverityLow, ""},
		{"k8s.workload.no_liveness", contracts.SeverityLow, ""},
		{"k8s.workload.no_pdb", contracts.SeverityMedium, "k8s.node_drain_sim"},
		{"k8s.workload.no_readiness", contracts.SeverityMedium, "k8s.pod_kill"},
		{"k8s.workload.no_resources", contracts.SeverityMedium, "k8s.cpu_stress"},
		{"k8s.workload.single_node", contracts.SeverityHigh, "k8s.node_drain_sim"},
		{"k8s.workload.single_replica", contracts.SeverityHigh, "k8s.pod_kill"},
		{"k8s.workload.single_zone", contracts.SeverityHigh, "k8s.zone_partition"},
	}
	var got []string
	for _, c := range check.All() {
		if c.Meta().Provider == "k8s" {
			got = append(got, c.Meta().ID)
		}
	}
	var ids []string
	for _, w := range want {
		ids = append(ids, w.id)
	}
	if diff := cmp.Diff(ids, got); diff != "" {
		t.Fatalf("registered k8s checks (-want +got):\n%s", diff)
	}
	for _, w := range want {
		c := mustCheck(t, w.id)
		m := c.Meta()
		if m.DefaultSeverity != w.sev {
			t.Errorf("%s severity = %s, want %s", w.id, m.DefaultSeverity, w.sev)
		}
		if m.Serious {
			t.Errorf("%s must not be serious", w.id)
		}
		if err := m.Validate(); err != nil {
			t.Errorf("%s: %v", w.id, err)
		}
		if len(m.Tags) == 0 || !slices.Contains(m.Tags, "kubernetes") && w.id != "k8s.cert.expiring" {
			t.Errorf("%s tags = %v", w.id, m.Tags)
		}
		for _, tag := range m.Tags {
			if !slices.Contains(personaTags, tag) {
				t.Errorf("%s: tag %q is not in the persona tag list", w.id, tag)
			}
		}
	}
}

func TestWorkloadChecksSpanDeploymentsAndStatefulSets(t *testing.T) {
	for _, id := range []string{"k8s.workload.single_replica", "k8s.workload.no_pdb", "k8s.workload.no_readiness"} {
		got := mustCheck(t, id).Meta().ResourceKinds
		if diff := cmp.Diff([]string{"apps/v1/Deployment", "apps/v1/StatefulSet"}, got); diff != "" {
			t.Errorf("%s kinds (-want +got):\n%s", id, diff)
		}
	}
}

// Every hint a check can emit must be a real catalog action that accepts the
// workload kinds checks emit findings on.
func TestExperimentHintsAreCatalogActions(t *testing.T) {
	cat := experiments.Default()
	for _, hint := range []string{"k8s.pod_kill", "k8s.node_drain_sim", "k8s.cpu_stress", "k8s.zone_partition"} {
		a, ok := cat.Get(hint)
		if !ok {
			t.Errorf("%s is not in the experiment catalog", hint)
			continue
		}
		for _, kind := range []string{"apps/v1/Deployment", "apps/v1/StatefulSet"} {
			if !slices.Contains(a.ResourceKinds, kind) {
				t.Errorf("%s does not accept %s (kinds %v)", hint, kind, a.ResourceKinds)
			}
		}
	}
}
