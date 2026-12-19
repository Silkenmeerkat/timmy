package aws

import (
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
