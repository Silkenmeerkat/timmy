package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var asgMinOneMeta = contracts.CheckMeta{
	ID:              "aws.asg.min_one",
	Title:           "Auto Scaling group can shrink to one instance or fewer",
	Provider:        "aws",
	ResourceKinds:   []string{"ec2.autoscaling_group"},
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"availability", "scaling"},
	Docs:            "A group whose minimum size is 1 or less has no redundancy: replacing the only instance means an outage. Keep the minimum at 2 or more across zones.",
}

func init() { register(asgMinOneMeta, "ec2.terminate_one", asgMinOne) }

func asgMinOne(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, minSize, ok := intOf(ix, res, "min_size")
	if !ok || minSize > 1 {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("Auto Scaling group %s has a minimum size of %d.", shortName(res.ID), minSize),
		blast:    "Losing or replacing the last instance leaves the service with no capacity until a new one is healthy.",
		remediation: fmt.Sprintf("Raise the minimum:\n\nresource \"aws_autoscaling_group\" \"main\" {\n  name     = %q\n  min_size = 2\n}",
			shortName(res.ID)),
		terraform: atAddress(res, "min_size = 2"),
	}, true
}
