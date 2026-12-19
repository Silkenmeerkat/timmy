package k8s

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestSingleNode(t *testing.T) {
	c := mustCheck(t, "k8s.workload.single_node")
	rows := []row{
		{name: "three pods one node", over: map[string]any{"placement.distinct_nodes": 1}, want: true},
		{name: "two pods one node", over: map[string]any{"placement.pods": 2, "placement.distinct_nodes": 1}, want: true},
		{name: "statefulset", kind: "apps/v1/StatefulSet", over: map[string]any{"placement.distinct_nodes": 1}, want: true},
		{name: "one pod is trivially on one node", over: map[string]any{"placement.pods": 1, "placement.distinct_nodes": 1}},
		{name: "two nodes", over: map[string]any{"placement.distinct_nodes": 2}},
		{name: "nothing placed", over: map[string]any{"placement.pods": 0, "placement.distinct_nodes": 0}},
		{name: "pods unknown", over: map[string]any{"placement.pods": missing, "placement.distinct_nodes": 1}},
		{name: "nodes unknown", over: map[string]any{"placement.distinct_nodes": missing}},
		{name: "nodes wrong type", over: map[string]any{"placement.distinct_nodes": "1"}},
	}
	runRows(t, c, rows, contracts.SeverityHigh, "k8s.node_drain_sim", app("placement.pods", "placement.distinct_nodes"))
}

func TestSingleNodeText(t *testing.T) {
	res := resource("apps/v1/Deployment", "legacy/worker", nil)
	got := runCheck(t, mustCheck(t, "k8s.workload.single_node"), index(factsFor(t, res, with(map[string]any{"placement.pods": 3, "placement.distinct_nodes": 1}))))
	if len(got) != 1 {
		t.Fatalf("got %d findings", len(got))
	}
	if want := "All 3 pods of Deployment legacy/worker run on one node."; got[0].Detail != want {
		t.Errorf("Detail = %q, want %q", got[0].Detail, want)
	}
}

func TestSingleZone(t *testing.T) {
	c := mustCheck(t, "k8s.workload.single_zone")
	oneZone := func(t *testing.T) [][]contracts.Fact {
		return [][]contracts.Fact{node(t, "n1", "zone-a"), node(t, "n2", "zone-a")}
	}
	nodeEv := func(ids ...string) []string {
		out := app("placement.pods", "placement.distinct_zones")
		for _, id := range ids {
			out = append(out, factIDs(resource("v1/Node", id, nil), "node.zone")...)
		}
		return out
	}
	over := map[string]any{"placement.distinct_zones": 1}

	t.Run("one zone used, cluster has two", func(t *testing.T) {
		runRows(t, c, []row{{name: "x", over: over, want: true, extra: [][]contracts.Fact{node(t, "n1", "zone-a"), node(t, "n2", "zone-b")}}},
			contracts.SeverityHigh, "k8s.zone_partition", nodeEv("n1", "n2"))
	})
	t.Run("unzoned nodes are not zones and not cited", func(t *testing.T) {
		runRows(t, c, []row{{name: "x", over: over, want: true, extra: [][]contracts.Fact{node(t, "n0", ""), node(t, "n1", "zone-a"), node(t, "n2", "zone-b")}}},
			contracts.SeverityHigh, "k8s.zone_partition", nodeEv("n1", "n2"))
	})
	t.Run("statefulset", func(t *testing.T) {
		runRows(t, c, []row{{name: "x", kind: "apps/v1/StatefulSet", over: over, want: true, extra: [][]contracts.Fact{node(t, "n1", "zone-a"), node(t, "n2", "zone-b")}}},
			contracts.SeverityHigh, "k8s.zone_partition", nodeEv("n1", "n2"))
	})
	t.Run("two zones is enough to need spread: two pods", func(t *testing.T) {
		runRows(t, c, []row{{name: "x", over: map[string]any{"placement.pods": 2, "placement.distinct_zones": 1}, want: true, extra: [][]contracts.Fact{node(t, "n1", "zone-a"), node(t, "n2", "zone-b")}}},
			contracts.SeverityHigh, "k8s.zone_partition", nodeEv("n1", "n2"))
	})
	negatives := []row{
		{name: "cluster has a single zone", over: over, extra: oneZone(t)},
		{name: "cluster zones unknown", over: over, extra: [][]contracts.Fact{node(t, "n1", ""), node(t, "n2", "")}},
		{name: "no nodes in facts", over: over},
		{name: "two zones used", over: map[string]any{"placement.distinct_zones": 2}, extra: [][]contracts.Fact{node(t, "n1", "zone-a"), node(t, "n2", "zone-b")}},
		{name: "one pod", over: map[string]any{"placement.pods": 1, "placement.distinct_zones": 1}, extra: [][]contracts.Fact{node(t, "n1", "zone-a"), node(t, "n2", "zone-b")}},
		{name: "no zone known for pods", over: map[string]any{"placement.distinct_zones": 0}, extra: [][]contracts.Fact{node(t, "n1", "zone-a"), node(t, "n2", "zone-b")}},
		{name: "zones fact unknown", over: map[string]any{"placement.distinct_zones": missing}, extra: [][]contracts.Fact{node(t, "n1", "zone-a"), node(t, "n2", "zone-b")}},
		{name: "pods fact unknown", over: map[string]any{"placement.pods": missing, "placement.distinct_zones": 1}, extra: [][]contracts.Fact{node(t, "n1", "zone-a"), node(t, "n2", "zone-b")}},
	}
	runRows(t, c, negatives, contracts.SeverityHigh, "k8s.zone_partition", nil)
}

func TestSingleZoneIgnoresNonStringZone(t *testing.T) {
	bad, err := contracts.NewFact(resource("v1/Node", "n3", nil), "node.zone", 7, "test", testNow)
	if err != nil {
		t.Fatal(err)
	}
	r := row{name: "x", over: map[string]any{"placement.distinct_zones": 1}, extra: [][]contracts.Fact{{bad}, node(t, "n1", "zone-a")}}
	runRows(t, mustCheck(t, "k8s.workload.single_zone"), []row{r}, contracts.SeverityHigh, "", nil)
}

func TestSingleZoneText(t *testing.T) {
	res := resource("apps/v1/Deployment", "legacy/pinned", nil)
	ix := index(factsFor(t, res, with(map[string]any{"placement.distinct_zones": 1})), node(t, "n1", "zone-a"), node(t, "n2", "zone-b"), node(t, "n3", "zone-a"))
	got := runCheck(t, mustCheck(t, "k8s.workload.single_zone"), ix)
	if len(got) != 1 {
		t.Fatalf("got %d findings", len(got))
	}
	if want := "All 3 pods of Deployment legacy/pinned run in one zone while the cluster spans 2 zones."; got[0].Detail != want {
		t.Errorf("Detail = %q, want %q", got[0].Detail, want)
	}
}

func TestNoHPA(t *testing.T) {
	c := mustCheck(t, "k8s.workload.no_hpa")
	rows := []row{
		{name: "deployment without hpa", over: map[string]any{"hpa.covered": false}, want: true},
		{name: "has hpa", over: map[string]any{"hpa.covered": true}},
		{name: "statefulset is out of scope", kind: "apps/v1/StatefulSet", over: map[string]any{"hpa.covered": false}},
		{name: "hpa unknown", over: map[string]any{"hpa.covered": missing}},
		{name: "hpa wrong type", over: map[string]any{"hpa.covered": 0}},
		{name: "replicas unknown", over: map[string]any{"workload.replicas": missing, "hpa.covered": false}},
	}
	runRows(t, c, rows, contracts.SeverityLow, "", app("workload.replicas", "hpa.covered"))
}

func TestNoHPAText(t *testing.T) {
	res := resource("apps/v1/Deployment", "legacy/api", nil)
	got := runCheck(t, mustCheck(t, "k8s.workload.no_hpa"), index(factsFor(t, res, with(map[string]any{"workload.replicas": 4, "hpa.covered": false}))))
	if len(got) != 1 {
		t.Fatalf("got %d findings", len(got))
	}
	if want := "Deployment legacy/api has a fixed 4 replicas and no HorizontalPodAutoscaler."; got[0].Detail != want {
		t.Errorf("Detail = %q, want %q", got[0].Detail, want)
	}
}

func TestSingleZoneSkipsNodesWithoutZoneFact(t *testing.T) {
	ready, err := contracts.NewFact(resource("v1/Node", "n0", nil), "node.ready", true, "test", testNow)
	if err != nil {
		t.Fatal(err)
	}
	r := row{name: "x", over: map[string]any{"placement.distinct_zones": 1}, extra: [][]contracts.Fact{{ready}, node(t, "n1", "zone-a")}}
	runRows(t, mustCheck(t, "k8s.workload.single_zone"), []row{r}, contracts.SeverityHigh, "", nil)
}
