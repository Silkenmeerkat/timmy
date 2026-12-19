package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var vpcSingleNATMeta = contracts.CheckMeta{
	ID:              "aws.vpc.single_nat",
	Title:           "One NAT gateway serves several Availability Zones",
	Provider:        "aws",
	ResourceKinds:   []string{"network.vpc"},
	DefaultSeverity: contracts.SeverityMedium,
	Tags:            []string{"network", "availability"},
	Docs:            "A single NAT gateway lives in one zone. If that zone fails, private subnets in every other zone lose outbound internet access. Run one NAT gateway per zone.",
}

func init() { register(vpcSingleNATMeta, "network.blackhole_az", vpcSingleNAT) }

func vpcSingleNAT(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	nf, nats, ok := intOf(ix, res, "nat_gateway.count")
	if !ok || nats != 1 {
		return hit{}, false
	}
	af, azs, ok := listOf(ix, res, "subnet.azs")
	if !ok || len(azs) < 2 {
		return hit{}, false
	}
	return hit{
		evidence: []string{nf.ID, af.ID},
		detail:   fmt.Sprintf("VPC %s has one NAT gateway for subnets in %d Availability Zones.", shortName(res.ID), len(azs)),
		blast:    "If the NAT gateway's zone fails, private subnets in the other zones lose outbound internet access.",
		remediation: "Create one NAT gateway per zone and route each zone's private subnets to its own:\n\n" +
			"resource \"aws_nat_gateway\" \"per_az\" {\n  for_each      = toset(var.azs)\n  allocation_id = aws_eip.nat[each.key].id\n  subnet_id     = aws_subnet.public[each.key].id\n}",
	}, true
}
