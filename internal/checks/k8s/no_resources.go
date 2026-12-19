package k8s

import (
	"fmt"
	"strings"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var noResourcesMeta = contracts.CheckMeta{
	ID:              "k8s.workload.no_resources",
	Title:           "Container is missing resource requests or limits",
	Provider:        providerK8s,
	ResourceKinds:   workloadKinds,
	DefaultSeverity: contracts.SeverityMedium,
	Tags:            []string{"capacity", "kubernetes"},
	Docs:            "Without requests the scheduler cannot place pods sensibly, and without limits one container can starve its neighbours. Set CPU and memory requests and limits on every container.",
}

func init() { check.Register(check.Func(noResourcesMeta, noResources)) }

// resourceKeys are checked in this order; the dotted form is for humans.
var resourceKeys = []string{"requests_cpu", "requests_memory", "limits_cpu", "limits_memory"}

func noResources(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	var out findings
	for _, res := range workloads(ix) {
		perKey := map[string][]containerFact{}
		for _, key := range resourceKeys {
			cfs, ok := containerFacts(ix, res, key)
			if !ok {
				break
			}
			perKey[key] = cfs
		}
		if len(perKey) != len(resourceKeys) {
			continue
		}
		var parts, evidence, snippets []string
		for i, first := range perKey[resourceKeys[0]] {
			var gaps []string
			for _, key := range resourceKeys {
				cf := perKey[key][i]
				if cf.Found && cf.Fact.IsNull() {
					gaps = append(gaps, strings.Replace(key, "_", ".", 1))
					evidence = append(evidence, cf.Fact.ID)
				}
			}
			if len(gaps) == 0 {
				continue
			}
			parts = append(parts, fmt.Sprintf("container %s has no %s", first.Name, strings.Join(gaps, ", ")))
			snippets = append(snippets, fmt.Sprintf("        - name: %s\n          resources:\n            requests: {cpu: 100m, memory: 128Mi} # size from observed usage\n            limits: {cpu: 500m, memory: 256Mi}\n", first.Name))
		}
		if len(parts) == 0 {
			continue
		}
		out.add(noResourcesMeta, res, evidence,
			fmt.Sprintf("%s: %s.", subject(res), strings.Join(parts, "; ")),
			fmt.Sprintf("Pods of %s can be scheduled onto full nodes, evicted first under memory pressure, or starve neighbours.", res.ID),
			"Set requests and limits on each listed container:\n\n"+containerSnippet(snippets...),
			"k8s.cpu_stress")
	}
	return out.list, out.err
}
