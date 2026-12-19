package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var rdsNoDeletionProtectionMeta = contracts.CheckMeta{
	ID:              "aws.rds.no_deletion_protection",
	Title:           "RDS has no deletion protection",
	Provider:        "aws",
	ResourceKinds:   rdsKinds(),
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"data", "config"},
	Docs:            "Deletion protection stops a console click, a bad Terraform plan or a script from deleting the database. Turn it on and clear it deliberately when a deletion is intended.",
}

func init() { register(rdsNoDeletionProtectionMeta, "", rdsNoDeletionProtection) }

func rdsNoDeletionProtection(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, on, ok := boolOf(ix, res, "deletion_protection")
	if !ok || on {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("Deletion protection is off on %s.", shortName(res.ID)),
		blast:    "One mistaken delete, from the console, a script or a Terraform destroy, removes the database.",
		remediation: fmt.Sprintf("Enable deletion protection:\n\nresource %q %q {\n  identifier          = %q\n  deletion_protection = true\n}",
			rdsTerraformType(res.Kind), "main", shortName(res.ID)),
		terraform: atAddress(res, "deletion_protection = true"),
	}, true
}
