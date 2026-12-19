package k8s

import (
	"fmt"
	"slices"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var singleZoneMeta = contracts.CheckMeta{
	ID:              "k8s.workload.single_zone",
	Title:           "All pods run in one zone",
	Provider:        providerK8s,
	ResourceKinds:   workloadKinds,
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"availability", "kubernetes"},
	Docs:            "When the cluster spans several zones but a workload sits in one, a zone outage takes every replica down. Spread pods with topologySpreadConstraints on topology.kubernetes.io/zone.",
}

func init() { check.Register(check.Func(singleZoneMeta, singleZone)) }

func singleZone(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	zones, zoneEvidence := clusterZones(ix)
	if len(zones) < 2 {
		return nil, nil
	}
	var out findings
	for _, res := range workloads(ix) {
		pods, podsID, ok := intFact(ix, res, "placement.pods")
		if !ok || pods < 2 {
			continue
		}
		used, usedID, ok := intFact(ix, res, "placement.distinct_zones")
		if !ok || used != 1 {
			continue
		}
		evidence := append([]string{podsID, usedID}, zoneEvidence...)
		out.add(singleZoneMeta, res, evidence,
			fmt.Sprintf("All %d pods of %s run in one zone while the cluster spans %d zones.", pods, subject(res), len(zones)),
			fmt.Sprintf("A single zone outage takes all %d pods of %s down together.", pods, res.ID),
			"Spread the pods across zones:\n\n"+
				"spec:\n  template:\n    spec:\n      topologySpreadConstraints:\n"+
				"        - maxSkew: 1\n          topologyKey: topology.kubernetes.io/zone\n          whenUnsatisfiable: DoNotSchedule\n          labelSelector:\n            matchLabels:\n              app: "+nameOf(res)+" # use your pod template labels",
			"k8s.zone_partition")
	}
	return out.list, out.err
}

// clusterZones returns the distinct zones nodes report and the node.zone Facts
// that state them, in node id order.
func clusterZones(ix *contracts.FactIndex) (zones, evidence []string) {
	for _, n := range ix.ByKind(kindNode) {
		f, ok := ix.Value(n.ID, "node.zone")
		if !ok {
			continue
		}
		z, ok := f.Str()
		if !ok {
			continue
		}
		evidence = append(evidence, f.ID)
		if !slices.Contains(zones, z) {
			zones = append(zones, z)
		}
	}
	return zones, evidence
}
