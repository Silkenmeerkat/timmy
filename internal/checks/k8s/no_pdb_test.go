package k8s

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestNoPDB(t *testing.T) {
	c := mustCheck(t, "k8s.workload.no_pdb")
	rows := []row{
		{name: "two replicas without pdb", over: map[string]any{"workload.replicas": 2, "pdb.covered": false}, want: true},
		{name: "statefulset", kind: "apps/v1/StatefulSet", over: map[string]any{"pdb.covered": false}, want: true},
		{name: "single replica is another check's job", over: map[string]any{"workload.replicas": 1, "pdb.covered": false}},
		{name: "covered", over: map[string]any{"pdb.covered": true}},
		{name: "pdb unknown", over: map[string]any{"pdb.covered": missing}},
		{name: "pdb wrong type", over: map[string]any{"pdb.covered": "no"}},
		{name: "replicas unknown", over: map[string]any{"workload.replicas": missing, "pdb.covered": false}},
	}
	runRows(t, c, rows, contracts.SeverityMedium, "k8s.node_drain_sim", app("workload.replicas", "pdb.covered"))
}

func TestNoPDBFindingText(t *testing.T) {
	res := resource("apps/v1/StatefulSet", "shop/db", nil)
	got := runCheck(t, mustCheck(t, "k8s.workload.no_pdb"), index(factsFor(t, res, with(map[string]any{"workload.replicas": 3, "pdb.covered": false}))))
	if len(got) != 1 {
		t.Fatalf("got %d findings", len(got))
	}
	if want := "StatefulSet shop/db runs 3 replicas but no PodDisruptionBudget selects its pods."; got[0].Detail != want {
		t.Errorf("Detail = %q, want %q", got[0].Detail, want)
	}
	wantRem := "Add a PodDisruptionBudget that matches the pod labels:\n\n" +
		"apiVersion: policy/v1\nkind: PodDisruptionBudget\nmetadata:\n  name: db\n  namespace: shop\nspec:\n  maxUnavailable: 1\n  selector:\n    matchLabels:\n      app: db # use your pod template labels"
	if got[0].Remediation != wantRem {
		t.Errorf("Remediation = %q, want %q", got[0].Remediation, wantRem)
	}
}
