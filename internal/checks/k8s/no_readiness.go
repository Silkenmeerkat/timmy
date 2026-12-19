package k8s

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var noReadinessMeta = contracts.CheckMeta{
	ID:              "k8s.workload.no_readiness",
	Title:           "Container has no readiness probe",
	Provider:        providerK8s,
	ResourceKinds:   workloadKinds,
	DefaultSeverity: contracts.SeverityMedium,
	Tags:            []string{"availability", "kubernetes"},
	Docs:            "Without a readinessProbe Kubernetes sends traffic to pods that are still starting or already broken, and rollouts cannot tell a healthy pod from a dead one. Add a readinessProbe to every container.",
}

func init() { check.Register(check.Func(noReadinessMeta, noReadiness)) }

func noReadiness(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	var out findings
	for _, res := range workloads(ix) {
		cfs, ok := containerFacts(ix, res, "readiness_probe")
		if !ok {
			continue
		}
		var names, evidence, snippets []string
		for _, cf := range cfs {
			if v, ok := cf.Fact.Bool(); cf.Found && ok && !v {
				names = append(names, cf.Name)
				evidence = append(evidence, cf.Fact.ID)
				snippets = append(snippets, fmt.Sprintf("        - name: %s\n          readinessProbe:\n            httpGet: {path: /ready, port: 8080} # use your health endpoint\n", cf.Name))
			}
		}
		if len(names) == 0 {
			continue
		}
		out.add(noReadinessMeta, res, evidence,
			fmt.Sprintf("%s: container(s) %s have no readinessProbe.", subject(res), joinNames(names)),
			fmt.Sprintf("%s can receive traffic and rolling updates can proceed while pods are not ready to serve.", res.ID),
			"Add a readinessProbe to each listed container:\n\n"+containerSnippet(snippets...),
			"k8s.pod_kill")
	}
	return out.list, out.err
}
