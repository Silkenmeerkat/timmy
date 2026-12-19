package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var rdsSingleAZMeta = contracts.CheckMeta{
	ID:              "aws.rds.single_az",
	Title:           "RDS runs in a single Availability Zone",
	Provider:        "aws",
	ResourceKinds:   rdsKinds(),
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"availability"},
	Docs:            "Without a Multi-AZ standby, an Availability Zone outage or maintenance event takes the database down until AWS restores it. Enable Multi-AZ.",
}

// No experiment hint: rds.failover needs a Multi-AZ standby, which is what this
// finding says is missing, and ec2.az_outage_sim only stops EC2 instances.
func init() { register(rdsSingleAZMeta, "", rdsSingleAZ) }

func rdsSingleAZ(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, multi, ok := boolOf(ix, res, "multi_az")
	if !ok || multi {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("%s has no Multi-AZ standby.", shortName(res.ID)),
		blast:    "An Availability Zone failure takes this database, and everything that depends on it, offline.",
		remediation: fmt.Sprintf("Enable Multi-AZ:\n\nresource %q %q {\n  identifier = %q\n  multi_az   = true\n}",
			rdsTerraformType(res.Kind), "main", shortName(res.ID)),
		terraform: atAddress(res, "multi_az = true"),
	}, true
}
