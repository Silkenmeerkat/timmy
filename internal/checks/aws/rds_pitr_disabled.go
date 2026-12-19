package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var rdsPITRDisabledMeta = contracts.CheckMeta{
	ID:              "aws.rds.pitr_disabled",
	Title:           "RDS has no point-in-time recovery",
	Provider:        "aws",
	ResourceKinds:   rdsKinds(),
	DefaultSeverity: contracts.SeverityCritical,
	Tags:            []string{"backup", "data"},
	Serious:         true,
	Docs:            "A backup retention of 0 turns automated backups off, so there is no point-in-time recovery and no automated snapshot to restore. Set a retention of at least 7 days.",
}

func init() { register(rdsPITRDisabledMeta, "", rdsPITRDisabled) }

func rdsPITRDisabled(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, days, ok := intOf(ix, res, "backup.retention_days")
	if !ok || days != 0 {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("Automated backups are turned off on %s (retention is 0 days), so point-in-time recovery is unavailable.", shortName(res.ID)),
		blast:    "If the database is corrupted, deleted or overwritten, its data cannot be recovered.",
		remediation: fmt.Sprintf("Turn automated backups on:\n\nresource %q %q {\n  identifier              = %q\n  backup_retention_period = %d\n}",
			rdsTerraformType(res.Kind), "main", shortName(res.ID), minRetentionDays),
		terraform: atAddress(res, fmt.Sprintf("backup_retention_period = %d", minRetentionDays)),
	}, true
}
