package k8s

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var latestTagMeta = contracts.CheckMeta{
	ID:              "k8s.workload.latest_tag",
	Title:           "Container image uses the latest tag",
	Provider:        providerK8s,
	ResourceKinds:   workloadKinds,
	DefaultSeverity: contracts.SeverityLow,
	Tags:            []string{"config", "kubernetes"},
	Docs:            "The latest tag (or no tag) is mutable: pods on different nodes can run different code and a rollback has nothing to return to. Pin images to a version tag or a digest.",
}

func init() { check.Register(check.Func(latestTagMeta, latestTag)) }

// latestTag flags tag "latest". The scout reports an image with neither tag
// nor digest as "latest" and a digest-only image as a null tag, so a null tag
// means pinned (or unknown) and is never flagged.
func latestTag(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	var out findings
	for _, res := range workloads(ix) {
		cfs, ok := containerFacts(ix, res, "image_tag")
		if !ok {
			continue
		}
		var names, evidence, snippets []string
		for _, cf := range cfs {
			if tag, ok := cf.Fact.Str(); cf.Found && ok && tag == "latest" {
				names = append(names, cf.Name)
				evidence = append(evidence, cf.Fact.ID)
				snippets = append(snippets, fmt.Sprintf("        - name: %s\n          image: registry.example.com/team/%s:1.2.3 # pin a version tag or @sha256 digest\n", cf.Name, cf.Name))
			}
		}
		if len(names) == 0 {
			continue
		}
		out.add(latestTagMeta, res, evidence,
			fmt.Sprintf("%s: container(s) %s use the mutable image tag latest (or no tag).", subject(res), joinNames(names)),
			fmt.Sprintf("Restarts of %s can silently pull different code, and rollbacks have no fixed version to return to.", res.ID),
			"Pin each listed image:\n\n"+containerSnippet(snippets...),
			"")
	}
	return out.list, out.err
}
