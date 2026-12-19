package k8s

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var noLivenessMeta = contracts.CheckMeta{
	ID:              "k8s.workload.no_liveness",
	Title:           "Workload has no liveness probe",
	Provider:        providerK8s,
	ResourceKinds:   workloadKinds,
	DefaultSeverity: contracts.SeverityLow,
	Tags:            []string{"availability", "kubernetes"},
	Docs:            "Without a livenessProbe a hung process is never restarted. The check fires only when no container of the workload has one, because sidecars such as exporters often go without.",
}

func init() { check.Register(check.Func(noLivenessMeta, noLiveness)) }

// noLiveness fires when every container's liveness fact is known and none of
// them is true. Any container with a probe, or any unknown fact, silences it.
func noLiveness(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	var out findings
	for _, res := range workloads(ix) {
		cfs, ok := containerFacts(ix, res, "liveness_probe")
		if !ok || len(cfs) == 0 {
			continue
		}
		var names, evidence []string
		unprobed := true
		for _, cf := range cfs {
			v, isBool := cf.Fact.Bool()
			if !cf.Found || !isBool || v {
				unprobed = false
				break
			}
			names = append(names, cf.Name)
			evidence = append(evidence, cf.Fact.ID)
		}
		if !unprobed {
			continue
		}
		out.add(noLivenessMeta, res, evidence,
			fmt.Sprintf("%s: no container (%s) has a livenessProbe.", subject(res), joinNames(names)),
			fmt.Sprintf("A hung process in %s keeps its pod \"running\" and is never restarted.", res.ID),
			"Add a livenessProbe to the main container:\n\n"+
				containerSnippet(fmt.Sprintf("        - name: %s\n          livenessProbe:\n            httpGet: {path: /healthz, port: 8080} # use your health endpoint\n            failureThreshold: 3\n", names[0])),
			"")
	}
	return out.list, out.err
}
