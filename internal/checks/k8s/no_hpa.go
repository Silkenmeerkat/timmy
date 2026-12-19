package k8s

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var noHPAMeta = contracts.CheckMeta{
	ID:              "k8s.workload.no_hpa",
	Title:           "Deployment has fixed replicas and no autoscaler",
	Provider:        providerK8s,
	ResourceKinds:   []string{kindDeployment},
	DefaultSeverity: contracts.SeverityLow,
	Tags:            []string{"scaling", "kubernetes"},
	Docs:            "A fixed replica count cannot absorb a load spike or shrink when idle. Add a HorizontalPodAutoscaler with sensible minimum and maximum replicas.",
}

func init() { check.Register(check.Func(noHPAMeta, noHPA)) }

func noHPA(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	var out findings
	for _, res := range ix.ByKind(kindDeployment) {
		replicas, replicasID, ok := intFact(ix, res, "workload.replicas")
		if !ok {
			continue
		}
		covered, coveredID, ok := boolFact(ix, res, "hpa.covered")
		if !ok || covered {
			continue
		}
		out.add(noHPAMeta, res, []string{replicasID, coveredID},
			fmt.Sprintf("%s has a fixed %d replicas and no HorizontalPodAutoscaler.", subject(res), replicas),
			fmt.Sprintf("A load spike on %s cannot add capacity until someone scales it by hand.", res.ID),
			"Add a HorizontalPodAutoscaler:\n\n"+
				header("autoscaling/v2", "HorizontalPodAutoscaler", res)+
				"spec:\n  scaleTargetRef: {apiVersion: apps/v1, kind: Deployment, name: "+nameOf(res)+"}\n  minReplicas: 2\n  maxReplicas: 6\n  metrics:\n    - type: Resource\n      resource: {name: cpu, target: {type: Utilization, averageUtilization: 70}}",
			"")
	}
	return out.list, out.err
}
