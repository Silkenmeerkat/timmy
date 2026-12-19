package k8s

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestSingleReplica(t *testing.T) {
	c := mustCheck(t, "k8s.workload.single_replica")
	rows := []row{
		{name: "one replica", over: map[string]any{"workload.replicas": 1}, want: true},
		{name: "zero replicas", over: map[string]any{"workload.replicas": 0}, want: true},
		{name: "statefulset", kind: "apps/v1/StatefulSet", over: map[string]any{"workload.replicas": 1}, want: true},
		{name: "two replicas", over: map[string]any{"workload.replicas": 2}},
		{name: "replicas unknown", over: map[string]any{"workload.replicas": missing}},
		{name: "replicas null", over: map[string]any{"workload.replicas": nil}},
		{name: "replicas wrong type", over: map[string]any{"workload.replicas": "1"}},
		{name: "declared singleton", tags: map[string]string{"timmy.dev/singleton": "true"}, over: map[string]any{"workload.replicas": 1}},
		{name: "singleton label not true", tags: map[string]string{"timmy.dev/singleton": "false"}, over: map[string]any{"workload.replicas": 1}, want: true},
	}
	runRows(t, c, rows, contracts.SeverityHigh, "k8s.pod_kill", app("workload.replicas"))
}

func TestSingleReplicaFindingText(t *testing.T) {
	res := resource("apps/v1/Deployment", "legacy/api", nil)
	got := runCheck(t, mustCheck(t, "k8s.workload.single_replica"), index(factsFor(t, res, map[string]any{"workload.replicas": 1})))
	if len(got) != 1 {
		t.Fatalf("got %d findings", len(got))
	}
	f := got[0]
	if want := "Deployment legacy/api runs 1 replica(s)."; f.Detail != want {
		t.Errorf("Detail = %q, want %q", f.Detail, want)
	}
	wantRem := "Run at least 2 replicas, and spread them with topology constraints or anti-affinity:\n\n" +
		"apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\n  namespace: legacy\nspec:\n  replicas: 2\n\n" +
		"If the workload must stay a singleton, label it timmy.dev/singleton=\"true\" to record that decision."
	if f.Remediation != wantRem {
		t.Errorf("Remediation = %q, want %q", f.Remediation, wantRem)
	}
}
