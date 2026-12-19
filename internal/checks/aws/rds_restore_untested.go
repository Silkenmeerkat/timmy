package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	// restoreTestTag records when a restore of this database was last proven.
	restoreTestTag = "timmy:last-restore-test"
	// restoreTestMaxAge is how old that proof may be before it stops counting.
	restoreTestMaxAge = 90 * day
)

var rdsRestoreUntestedMeta = contracts.CheckMeta{
	ID:              "aws.rds.restore_untested",
	Title:           "RDS restore not tested in 90 days",
	Provider:        "aws",
	ResourceKinds:   rdsKinds(),
	DefaultSeverity: contracts.SeverityMedium,
	Tags:            []string{"backup", "data"},
	Docs:            "A backup that has never been restored is a hope, not a backup. Restore into a scratch instance at least every 90 days and record the date in the timmy:last-restore-test tag (RFC 3339 or YYYY-MM-DD).",
}

func init() { register(rdsRestoreUntestedMeta, "", rdsRestoreUntested) }

func rdsRestoreUntested(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, _, ok := intOf(ix, res, "backup.retention_days")
	if !ok {
		return hit{}, false
	}
	var why string
	raw, tagged := res.Tags[restoreTestTag]
	if !tagged {
		why = fmt.Sprintf("has no %s tag, so there is no evidence of a restore test", restoreTestTag)
	} else if at, valid := parseTime(raw); !valid {
		why = fmt.Sprintf("has a %s tag (%q) that is not a date", restoreTestTag, raw)
	} else if age := f.CollectedAt.Sub(at); age > restoreTestMaxAge {
		why = fmt.Sprintf("was last restore-tested %d days ago", int(age/day))
	} else {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("%s %s (limit: 90 days).", shortName(res.ID), why),
		blast:    "If the backups cannot be restored, this is only discovered during the outage that needs them.",
		remediation: fmt.Sprintf("Restore the latest snapshot into a scratch instance, verify it, delete it, then record the date:\n\nresource %q %q {\n  # ...\n  tags = {\n    %q = %q\n  }\n}",
			rdsTerraformType(res.Kind), "main", restoreTestTag, "YYYY-MM-DD"),
		terraform: atAddress(res, "tags = {", fmt.Sprintf("  %q = %q", restoreTestTag, "YYYY-MM-DD"), "}"),
	}, true
}
