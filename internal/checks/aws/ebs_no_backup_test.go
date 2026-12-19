package aws

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestEBSNoBackup(t *testing.T) {
	const snap, cov = "snapshot.latest_at", "backup.covered"
	// scanTime is 2026-06-01T12:00Z, so 7 days earlier is 2026-05-25T12:00Z.
	runRows(t, "aws.ebs.no_backup", "ebs.volume", contracts.SeverityMedium, "", []row{
		{"never snapshotted, not covered", map[string]any{snap: nil, cov: false}, nil, "", []string{snap, cov}},
		{"stale snapshot, not covered", map[string]any{snap: "2026-05-25T11:59:59Z", cov: false}, nil, "", []string{snap, cov}},
		{"snapshot exactly 7 days old", map[string]any{snap: "2026-05-25T12:00:00Z", cov: false}, nil, "", nil},
		{"fresh snapshot", map[string]any{snap: "2026-05-31T12:00:00Z", cov: false}, nil, "", nil},
		{"covered by a backup plan", map[string]any{snap: nil, cov: true}, nil, "", nil},
		{"snapshot listing unknown", map[string]any{cov: false}, nil, "", nil},
		{"backup coverage unknown", map[string]any{snap: nil}, nil, "", nil},
		{"unparseable snapshot time is unknown", map[string]any{snap: "soon", cov: false}, nil, "", nil},
		{"snapshot of the wrong type is unknown", map[string]any{snap: 5, cov: false}, nil, "", nil},
	})
}

func TestEBSNoBackupDetailSaysHowStale(t *testing.T) {
	r := ref("ebs.volume", "arn:aws:ec2:us-east-1:1:volume/vol-1")
	cases := map[string]string{
		"2026-05-22T12:00:00Z": "was last snapshotted 10 days ago",
	}
	for at, want := range cases {
		got := run(t, "aws.ebs.no_backup", fact(t, r, "snapshot.latest_at", at), fact(t, r, "backup.covered", false))
		if len(got) != 1 || !strings.Contains(got[0].Detail, want) {
			t.Errorf("%s: %+v", at, got)
		}
	}
	got := run(t, "aws.ebs.no_backup", fact(t, r, "snapshot.latest_at", nil), fact(t, r, "backup.covered", false))
	if len(got) != 1 || !strings.Contains(got[0].Detail, "has never been snapshotted") {
		t.Errorf("never: %+v", got)
	}
}
