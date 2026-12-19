package k8s

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var singleNodeMeta = contracts.CheckMeta{
	ID:              "k8s.workload.single_node",
	Title:           "All pods run on one node",
	Provider:        providerK8s,
	ResourceKinds:   workloadKinds,
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"availability", "kubernetes"},
	Docs:            "Replicas that share a node fail together when the node does. Spread them with topologySpreadConstraints or pod anti-affinity on kubernetes.io/hostname.",
}

func init() { check.Register(check.Func(singleNodeMeta, singleNode)) }

func singleNode(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	var out findings
	for _, res := range workloads(ix) {
		pods, podsID, ok := intFact(ix, res, "placement.pods")
		if !ok || pods < 2 {
			continue
		}
		nodes, nodesID, ok := intFact(ix, res, "placement.distinct_nodes")
		if !ok || nodes != 1 {
			continue
		}
		out.add(singleNodeMeta, res, []string{podsID, nodesID},
			fmt.Sprintf("All %d pods of %s run on one node.", pods, subject(res)),
			fmt.Sprintf("Losing that one node takes all %d pods of %s down together.", pods, res.ID),
			"Spread the pods across nodes:\n\n"+
				"spec:\n  template:\n    spec:\n      topologySpreadConstraints:\n"+
				"        - maxSkew: 1\n          topologyKey: kubernetes.io/hostname\n          whenUnsatisfiable: ScheduleAnyway\n          labelSelector:\n            matchLabels:\n              app: "+nameOf(res)+" # use your pod template labels",
			"k8s.node_drain_sim")
	}
	return out.list, out.err
}
