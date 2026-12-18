package memory

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var t0 = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

// testClock is a clock tests can move forward.
type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time { return c.now }

func (c *testClock) advance(d time.Duration) { c.now = c.now.Add(d) }

func newTestStore(t *testing.T) (*Store, *testClock) {
	t.Helper()
	clk := &testClock{now: t0}
	s, err := Open(context.Background(), "sqlite://"+filepath.Join(t.TempDir(), "timmy.db"), clk)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, clk
}

func ref(id string) contracts.ResourceRef {
	return contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "rds.db_instance", ID: id, Region: "us-east-1"}
}

func mustFact(t *testing.T, resource, key string, value any) contracts.Fact {
	t.Helper()
	f, err := contracts.NewFact(ref(resource), key, value, "aws:rds:Describe", t0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func mustFinding(t *testing.T, checkID, resource string, fact contracts.Fact) contracts.Finding {
	t.Helper()
	meta := contracts.CheckMeta{ID: checkID, Title: "t " + checkID, Provider: "aws", ResourceKinds: []string{"rds.db_instance"}, DefaultSeverity: contracts.SeverityHigh, Docs: "https://example.test/docs"}
	f, err := contracts.NewFinding(meta, ref(resource), contracts.FindingInput{
		Severity: contracts.SeverityHigh, Title: "no backups", Detail: "retention is 0",
		Evidence: []string{fact.ID}, BlastRadius: "all orders", Remediation: "set retention to 7",
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func mustDraft(t *testing.T) contracts.ExperimentDraft {
	t.Helper()
	d := contracts.ExperimentDraft{
		Request: contracts.ExperimentRequest{
			ID: "exp-1", FindingID: "f1", Action: "aws:ec2:stop-instances", Engine: contracts.EngineAWSFIS, Environment: "staging",
			Targets: []contracts.ResourceRef{ref("i-1")}, MaxTargets: 1, MaxCapacityPct: 10, DurationS: 60,
			Hypothesis: "service survives", StopConditions: []contracts.StopCondition{{Kind: contracts.StopCloudWatchAlarm, Ref: "alarm"}},
		},
		Rendered: "{}", Filename: "exp-1.json",
	}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	return d
}

func validStory(t *testing.T) contracts.Story {
	t.Helper()
	s := contracts.Story{FindingIDs: []string{"f1"}, Rank: 1, Headline: "h", Narrative: "n", CitedFactIDs: []string{"c1"}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	return s
}

// dbPathOf finds the SQLite file behind s.
func dbPathOf(t *testing.T, s *Store) string {
	t.Helper()
	return s.path
}
