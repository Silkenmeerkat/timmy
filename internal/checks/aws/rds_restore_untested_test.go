package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestRDSRestoreUntested(t *testing.T) {
	const k = "backup.retention_days"
	const tag = "timmy:last-restore-test"
	facts := map[string]any{k: 7}
	// scanTime is 2026-06-01T12:00Z; 90 days earlier is 2026-03-03T12:00Z.
	runRows(t, "aws.rds.restore_untested", "rds.db_instance", contracts.SeverityMedium, "", []row{
		{"no tag means no evidence of a restore", facts, nil, "", []string{k}},
		{"tags without the restore tag", facts, map[string]string{"env": "prod"}, "", []string{k}},
		{"restore 91 days ago", facts, map[string]string{tag: "2026-03-02T12:00:00Z"}, "", []string{k}},
		{"restore exactly 90 days ago", facts, map[string]string{tag: "2026-03-03T12:00:00Z"}, "", nil},
		{"restore yesterday", facts, map[string]string{tag: "2026-05-31T12:00:00Z"}, "", nil},
		{"date only tag, recent", facts, map[string]string{tag: "2026-05-01"}, "", nil},
		{"date only tag, old", facts, map[string]string{tag: "2025-01-01"}, "", []string{k}},
		{"unparseable tag is not evidence", facts, map[string]string{tag: "last tuesday"}, "", []string{k}},
		{"restore dated in the future counts as tested", facts, map[string]string{tag: "2026-07-01T00:00:00Z"}, "", nil},
		{"unknown retention fact is no finding", map[string]any{"engine": "mysql"}, nil, "", nil},
	})
}
