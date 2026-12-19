package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// ebsSnapshotMaxAge is how recent a volume's newest snapshot must be when no
// AWS Backup plan covers it.
const ebsSnapshotMaxAge = 7 * day

var ebsNoBackupMeta = contracts.CheckMeta{
	ID:              "aws.ebs.no_backup",
	Title:           "EBS volume has no recent snapshot or backup plan",
	Provider:        "aws",
	ResourceKinds:   []string{"ebs.volume"},
	DefaultSeverity: contracts.SeverityMedium,
	Tags:            []string{"backup", "data"},
	Docs:            "A volume with no snapshot in the last 7 days and no AWS Backup plan cannot be restored to a recent state. Add it to a backup plan.",
}

func init() { register(ebsNoBackupMeta, "", ebsNoBackup) }

// ebsNoBackup needs both the snapshot listing and the backup coverage to be
// known. "Now" is the moment the snapshot fact was collected.
func ebsNoBackup(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	sf, ok := ix.Value(res.ID, "snapshot.latest_at")
	if !ok {
		return hit{}, false
	}
	cf, covered, ok := boolOf(ix, res, "backup.covered")
	if !ok || covered {
		return hit{}, false
	}
	last := "has never been snapshotted"
	if !sf.IsNull() {
		raw, isStr := sf.Str()
		at, valid := parseTime(raw)
		if !isStr || !valid {
			return hit{}, false
		}
		age := sf.CollectedAt.Sub(at)
		if age <= ebsSnapshotMaxAge {
			return hit{}, false
		}
		last = fmt.Sprintf("was last snapshotted %d days ago", int(age/day))
	}
	return hit{
		evidence: []string{sf.ID, cf.ID},
		detail:   fmt.Sprintf("Volume %s %s and is not covered by an AWS Backup plan.", shortName(res.ID), last),
		blast:    "Data on the volume can only be restored to its last snapshot, if any, after a failure or deletion.",
		remediation: fmt.Sprintf("Cover the volume with a backup plan:\n\nresource \"aws_backup_selection\" \"ebs\" {\n  name         = \"ebs\"\n  plan_id      = aws_backup_plan.daily.id\n  iam_role_arn = aws_iam_role.backup.arn\n  resources    = [%q]\n}",
			res.ID),
	}, true
}
