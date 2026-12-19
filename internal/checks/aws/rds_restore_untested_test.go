package aws

import (
	"strings"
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

func TestRDSRestoreUntestedDetailSaysWhy(t *testing.T) {
	r := ref("rds.db_instance", "arn:aws:rds:us-east-1:1:db:orders")
	r.Tags = map[string]string{"timmy:last-restore-test": "2026-02-20T12:00:00Z"} // 101 days before scanTime
	got := run(t, "aws.rds.restore_untested", fact(t, r, "backup.retention_days", 7))
	if len(got) != 1 || !strings.Contains(got[0].Detail, "last restore-tested 101 days ago") {
		t.Fatalf("got %+v", got)
	}
	r.Tags = map[string]string{"timmy:last-restore-test": "never"}
	got = run(t, "aws.rds.restore_untested", fact(t, r, "backup.retention_days", 7))
	if len(got) != 1 || !strings.Contains(got[0].Detail, `("never") that is not a date`) {
		t.Fatalf("got %+v", got)
	}
}
