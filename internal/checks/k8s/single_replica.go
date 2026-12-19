package k8s

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// singletonLabel marks a workload that is deliberately a singleton. The scout
// carries labels (ResourceRef.Tags) but not annotations, so the opt-out is a
// label for now.
const singletonLabel = "timmy.dev/singleton"

var singleReplicaMeta = contracts.CheckMeta{
	ID:              "k8s.workload.single_replica",
	Title:           "Workload runs a single replica",
	Provider:        providerK8s,
	ResourceKinds:   workloadKinds,
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"availability", "kubernetes"},
	Docs:            "A workload with one replica is down whenever its pod is rescheduled, evicted or crashes. Run at least two replicas and spread them across nodes. Label a deliberate singleton timmy.dev/singleton=\"true\".",
}

func init() { check.Register(check.Func(singleReplicaMeta, singleReplica)) }

func singleReplica(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	var out findings
	for _, res := range workloads(ix) {
		replicas, id, ok := intFact(ix, res, "workload.replicas")
		if !ok || replicas > 1 || res.Tags[singletonLabel] == "true" {
			continue
		}
		out.add(singleReplicaMeta, res, []string{id},
			fmt.Sprintf("%s runs %d replica(s).", subject(res), replicas),
			fmt.Sprintf("Any restart, eviction or node loss takes %s fully offline until a new pod is ready.", res.ID),
			"Run at least 2 replicas, and spread them with topology constraints or anti-affinity:\n\n"+
				ownHeader(res)+"spec:\n  replicas: 2\n\n"+
				"If the workload must stay a singleton, label it "+singletonLabel+"=\"true\" to record that decision.",
			"k8s.pod_kill")
	}
	return out.list, out.err
}
