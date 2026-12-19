package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestRDSBackupRetention(t *testing.T) {
	const k = "backup.retention_days"
	rows := []row{
		{"six days is too short", map[string]any{k: 6}, nil, "", []string{k}},
		{"zero days is too short", map[string]any{k: 0}, nil, "", []string{k}},
		{"seven days is enough", map[string]any{k: 7}, nil, "", nil},
		{"thirty five days is enough", map[string]any{k: 35}, nil, "", nil},
		{"unknown retention is no finding", map[string]any{"multi_az": true}, nil, "", nil},
		{"null retention is no finding", map[string]any{k: nil}, nil, "", nil},
		{"string retention is no finding", map[string]any{k: "6"}, nil, "", nil},
	}
	runRows(t, "aws.rds.backup_retention", "rds.db_instance", contracts.SeverityHigh, "", rows)
	runRows(t, "aws.rds.backup_retention", "rds.db_cluster", contracts.SeverityHigh, "", rows[:1])
}

func TestRDSChecksCoverInstancesAndClusters(t *testing.T) {
	for _, id := range []string{"aws.rds.backup_retention", "aws.rds.pitr_disabled", "aws.rds.single_az", "aws.rds.no_deletion_protection", "aws.rds.no_read_replica", "aws.rds.restore_untested"} {
		kinds := lookup(t, id).Meta().ResourceKinds
		if len(kinds) != 2 || kinds[0] != "rds.db_instance" || kinds[1] != "rds.db_cluster" {
			t.Errorf("%s kinds = %v", id, kinds)
		}
	}
}
