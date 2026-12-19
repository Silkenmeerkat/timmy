package k8s

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var noPDBMeta = contracts.CheckMeta{
	ID:              "k8s.workload.no_pdb",
	Title:           "Replicated workload has no PodDisruptionBudget",
	Provider:        providerK8s,
	ResourceKinds:   workloadKinds,
	DefaultSeverity: contracts.SeverityMedium,
	Tags:            []string{"availability", "kubernetes"},
	Docs:            "Without a PodDisruptionBudget a node drain can evict every replica at once. Add a PDB that keeps a minimum of pods available.",
}

func init() { check.Register(check.Func(noPDBMeta, noPDB)) }

func noPDB(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	var out findings
	for _, res := range workloads(ix) {
		replicas, replicasID, ok := intFact(ix, res, "workload.replicas")
		if !ok || replicas <= 1 {
			continue
		}
		covered, coveredID, ok := boolFact(ix, res, "pdb.covered")
		if !ok || covered {
			continue
		}
		out.add(noPDBMeta, res, []string{replicasID, coveredID},
			fmt.Sprintf("%s runs %d replicas but no PodDisruptionBudget selects its pods.", subject(res), replicas),
			fmt.Sprintf("A node drain or upgrade can evict all %d replicas of %s at the same time.", replicas, res.ID),
			"Add a PodDisruptionBudget that matches the pod labels:\n\n"+
				header("policy/v1", "PodDisruptionBudget", res)+
				"spec:\n  maxUnavailable: 1\n  selector:\n    matchLabels:\n      app: "+nameOf(res)+" # use your pod template labels",
			"k8s.node_drain_sim")
	}
	return out.list, out.err
}
