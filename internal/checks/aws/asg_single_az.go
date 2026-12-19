package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var asgSingleAZMeta = contracts.CheckMeta{
	ID:              "aws.asg.single_az",
	Title:           "Auto Scaling group uses one Availability Zone",
	Provider:        "aws",
	ResourceKinds:   []string{"ec2.autoscaling_group"},
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"availability"},
	Docs:            "A group confined to one Availability Zone goes down with that zone. Spread it over at least two zones.",
}

func init() { register(asgSingleAZMeta, "ec2.az_outage_sim", asgSingleAZ) }

func asgSingleAZ(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, azs, ok := listOf(ix, res, "azs")
	if !ok || len(azs) != 1 {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("Auto Scaling group %s runs only in %s.", shortName(res.ID), azs[0]),
		blast:    "An outage of that Availability Zone takes every instance of the group offline at once.",
		remediation: fmt.Sprintf("Add a second zone:\n\nresource \"aws_autoscaling_group\" \"main\" {\n  name                = %q\n  vpc_zone_identifier = [aws_subnet.a.id, aws_subnet.b.id]\n}",
			shortName(res.ID)),
		terraform: atAddress(res, "vpc_zone_identifier = [aws_subnet.a.id, aws_subnet.b.id]"),
	}, true
}
