package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// minRetentionDays is the shortest backup retention that still allows a
// week-old mistake to be recovered.
const minRetentionDays = 7

var rdsBackupRetentionMeta = contracts.CheckMeta{
	ID:              "aws.rds.backup_retention",
	Title:           "RDS backups kept too briefly",
	Provider:        "aws",
	ResourceKinds:   rdsKinds(),
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"backup", "data"},
	Docs:            "Short retention limits point-in-time recovery: a bad deploy or deletion found after the window cannot be rolled back. Keep automated backups for at least 7 days.",
}

func init() { register(rdsBackupRetentionMeta, "", rdsBackupRetention) }

func rdsBackupRetention(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, days, ok := intOf(ix, res, "backup.retention_days")
	if !ok || days >= minRetentionDays {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("Automated backups of %s are kept for %d days; the minimum is %d.", shortName(res.ID), days, minRetentionDays),
		blast:    "Data damaged or deleted more than a few days ago cannot be restored from backup.",
		remediation: fmt.Sprintf("Raise the backup retention period to at least %d days:\n\nresource %q %q {\n  # ...\n  backup_retention_period = %d\n}",
			minRetentionDays, rdsTerraformType(res.Kind), "main", minRetentionDays),
		terraform: atAddress(res, fmt.Sprintf("backup_retention_period = %d", minRetentionDays)),
	}, true
}

// rdsTerraformType names the Terraform resource that manages an RDS kind.
func rdsTerraformType(kind string) string {
	if kind == "rds.db_cluster" {
		return "aws_rds_cluster"
	}
	return "aws_db_instance"
}
