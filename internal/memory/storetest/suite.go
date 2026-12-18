// Package storetest is the behaviour suite every memory.Store backend must
// pass. Unit tests run it on SQLite; integration tests run the same suite on
// SQLite and on a PostgreSQL container to prove the schema is portable.
package storetest

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Clock is a movable clock to give to memory.Open.
type Clock struct{ now time.Time }

// Now returns the current fake time.
func (c *Clock) Now() time.Time { return c.now }

// Advance moves the clock forward.
func (c *Clock) Advance(d time.Duration) { c.now = c.now.Add(d) }

// Start is the instant every Clock begins at.
var Start = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

// NewClock returns a Clock at Start.
func NewClock() *Clock { return &Clock{now: Start} }

// TB is the part of *testing.T the suite uses; tests of the suite itself fake it.
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
}

// Opener returns a fresh, empty Store (and its clock) for one subtest.
type Opener func(t *testing.T) (*memory.Store, *Clock)

// Run executes the whole suite, one fresh store per subtest.
func Run(t *testing.T, open Opener) {
	t.Helper()
	for name, fn := range map[string]func(TB, *memory.Store, *Clock){
		"TwoScanGrudgeAndFixed":   twoScanGrudgeAndFixed,
		"FactsSnapshotPerScan":    factsSnapshot,
		"StoriesAndDrafts":        storiesAndDrafts,
		"AuditAppendOnly":         auditRoundTrip,
		"Cache":                   cache,
		"OutcomesWindow":          outcomesWindow,
		"RouterOutcomeStore":      routerStore,
		"Evals":                   evals,
		"DismissedStaysDismissed": dismissed,
	} {
		t.Run(name, func(t *testing.T) {
			s, clk := open(t)
			fn(t, s, clk)
		})
	}
}

var ctx = context.Background()

func must(t TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// expect fails the test unless ok.
func expect(t TB, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}

// same fails the test when got differs from want.
func same(t TB, what string, want, got any, opts ...cmp.Option) {
	t.Helper()
	if diff := cmp.Diff(want, got, opts...); diff != "" {
		t.Fatalf("%s (-want +got):\n%s", what, diff)
	}
}

func ref(id string) contracts.ResourceRef {
	return contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "rds.db_instance", ID: id, Region: "us-east-1", Tags: map[string]string{"env": "prod"}}
}

func fact(t TB, resource, key string, v any) contracts.Fact {
	t.Helper()
	f, err := contracts.NewFact(ref(resource), key, v, "aws:rds:Describe", Start)
	must(t, err)
	return f
}

func finding(t TB, check, resource string, f contracts.Fact) contracts.Finding {
	t.Helper()
	meta := contracts.CheckMeta{ID: check, Title: check, Provider: "aws", ResourceKinds: []string{"rds.db_instance"}, DefaultSeverity: contracts.SeverityHigh, Docs: "https://example.test"}
	out, err := contracts.NewFinding(meta, ref(resource), contracts.FindingInput{
		Severity: contracts.SeverityHigh, Title: "no backups", Detail: "retention is 0", Evidence: []string{f.ID}, BlastRadius: "orders", Remediation: "set 7",
	})
	must(t, err)
	return out
}

func ids(fs []memory.TrackedFinding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Finding.ID)
	}
	return out
}

func twoScanGrudgeAndFixed(t TB, s *memory.Store, clk *Clock) {
	f1, f2 := fact(t, "db-1", "backup", 0), fact(t, "db-2", "backup", 0)
	a, b := finding(t, "aws.rds.backup", "db-1", f1), finding(t, "aws.rds.backup", "db-2", f2)

	scan1, err := s.StartScan(ctx)
	must(t, err)
	must(t, s.RecordFacts(ctx, scan1, []contracts.Fact{f1, f2}))
	d1, err := s.RecordFindings(ctx, scan1, []contracts.Finding{a, b})
	must(t, err)
	same(t, "scan 1 new", []string{a.ID, b.ID}, d1.New)
	grudges, err := s.Grudges(ctx, 0)
	must(t, err)
	expect(t, len(grudges) == 0, "grudges after one scan: %v", ids(grudges))

	clk.Advance(24 * time.Hour)
	scan2, err := s.StartScan(ctx)
	must(t, err)
	d2, err := s.RecordFindings(ctx, scan2, []contracts.Finding{a})
	must(t, err)
	same(t, "scan 2 delta", memory.Delta{Recurring: []string{a.ID}, Fixed: []string{b.ID}}, d2)
	grudges, err = s.Grudges(ctx, 0)
	must(t, err)
	expect(t, len(grudges) == 1, "grudges = %v", ids(grudges))
	g := grudges[0]
	same(t, "grudge", memory.TrackedFinding{Finding: a, Status: memory.StatusOpen, FirstSeen: Start, LastSeen: Start.Add(24 * time.Hour), TimesSeen: 2}, g)
	fixed, err := s.Findings(ctx, memory.StatusFixed)
	must(t, err)
	same(t, "fixed", []string{b.ID}, ids(fixed))
	latest, err := s.LatestScan(ctx)
	must(t, err)
	same(t, "latest scan", []string{a.ID}, ids(latest.Findings))
	expect(t, latest.ID == scan2, "latest scan id = %d, want %d", latest.ID, scan2)
}

func factsSnapshot(t TB, s *memory.Store, _ *Clock) {
	scan1, err := s.StartScan(ctx)
	must(t, err)
	scan2, err := s.StartScan(ctx)
	must(t, err)
	old, fresh := fact(t, "db-1", "retention", 0), fact(t, "db-1", "retention", 7)
	must(t, s.RecordFacts(ctx, scan1, []contracts.Fact{old, fact(t, "db-1", "multi_az", false)}))
	must(t, s.RecordFacts(ctx, scan2, []contracts.Fact{fresh}))
	got, err := s.LatestScan(ctx)
	must(t, err)
	same(t, "latest facts", []contracts.Fact{fresh}, got.Facts)
	first, err := s.ScanByID(ctx, scan1)
	must(t, err)
	expect(t, len(first.Facts) == 2, "scan 1 facts = %d, want 2", len(first.Facts))
}

func storiesAndDrafts(t TB, s *memory.Store, _ *Clock) {
	scan, err := s.StartScan(ctx)
	must(t, err)
	story := contracts.Story{FindingIDs: []string{"f1"}, Rank: 1, Headline: "h", Narrative: "n", Voice: "v", CitedFactIDs: []string{"c"}}
	draft := contracts.ExperimentDraft{
		Request: contracts.ExperimentRequest{
			ID: "e1", FindingID: "f1", Action: "aws:ec2:stop-instances", Engine: contracts.EngineAWSFIS, Environment: "staging",
			Targets: []contracts.ResourceRef{ref("i-1")}, MaxTargets: 1, MaxCapacityPct: 10, DurationS: 60,
			Hypothesis: "survives", StopConditions: []contracts.StopCondition{{Kind: contracts.StopCloudWatchAlarm, Ref: "alarm"}},
		},
		Rendered: "{}", Filename: "e1.json",
	}
	must(t, s.RecordStories(ctx, scan, []contracts.Story{story}))
	must(t, s.RecordDrafts(ctx, scan, []contracts.ExperimentDraft{draft}))
	got, err := s.LatestScan(ctx)
	must(t, err)
	same(t, "stories", []contracts.Story{story}, got.Stories)
	same(t, "drafts", []contracts.ExperimentDraft{draft}, got.Drafts)
}

func auditRoundTrip(t TB, s *memory.Store, _ *Clock) {
	var want []contracts.AuditEvent
	for i, kind := range []string{"scan.started", "llm.call", "policy.decision"} {
		e, err := contracts.NewAuditEvent(Start.Add(time.Duration(i)*time.Second), kind, "timmy", map[string]any{"n": i, "ok": true, "tags": []any{"a"}})
		must(t, err)
		must(t, s.Audit(e))
		want = append(want, e)
	}
	got, err := s.AuditLog().Events(ctx)
	must(t, err)
	same(t, "audit events", want, got)
}

func cache(t TB, s *memory.Store, _ *Clock) {
	_, ok, err := s.CacheGet(ctx, "k")
	must(t, err)
	expect(t, !ok, "unexpected cache hit")
	must(t, s.CachePut(ctx, "k", "one"))
	must(t, s.CachePut(ctx, "k", "two"))
	v, ok, err := s.CacheGet(ctx, "k")
	must(t, err)
	expect(t, ok && v == "two", "hit = %q, %v", v, ok)
}

func outcome(job contracts.JobType, model string, success float64) contracts.Outcome {
	return contracts.Outcome{Job: job, Model: model, Success: success, CostUSD: 0.25, LatencyMS: 300}
}

func outcomesWindow(t TB, s *memory.Store, clk *Clock) {
	must(t, s.RecordOutcome(ctx, outcome(contracts.JobRankFindings, "old", 0.1)))
	clk.Advance(2 * time.Hour)
	must(t, s.RecordOutcome(ctx, outcome(contracts.JobRankFindings, "new", 0.9)))
	must(t, s.RecordOutcome(ctx, outcome(contracts.JobChainStories, "other", 0.5)))
	got, err := s.Outcomes(ctx, contracts.JobRankFindings, time.Hour)
	must(t, err)
	same(t, "windowed outcomes", []contracts.Outcome{outcome(contracts.JobRankFindings, "new", 0.9)}, got)
	all, err := s.Outcomes(ctx, contracts.JobRankFindings, 0)
	must(t, err)
	expect(t, len(all) == 2, "all outcomes = %d, want 2", len(all))
}

func routerStore(t TB, s *memory.Store, _ *Clock) {
	for i := range 4 {
		must(t, s.Record(outcome(contracts.JobPersonaVoice, "m", float64(i)/10)))
	}
	got, err := s.Recent(contracts.JobPersonaVoice, "m", 2)
	must(t, err)
	want := []contracts.Outcome{outcome(contracts.JobPersonaVoice, "m", 0.2), outcome(contracts.JobPersonaVoice, "m", 0.3)}
	same(t, "recent outcomes", want, got, cmpFloat)
}

var cmpFloat = cmp.Comparer(func(a, b float64) bool { d := a - b; return d < 1e-9 && d > -1e-9 })

func evals(t TB, s *memory.Store, clk *Clock) {
	e := memory.EvalResult{Skill: "ranking", Job: contracts.JobRankFindings, Model: "qwen", Passed: 8, Total: 10}
	must(t, s.RecordEval(ctx, e))
	clk.Advance(time.Minute)
	must(t, s.RecordEval(ctx, memory.EvalResult{Skill: "voice", Job: contracts.JobPersonaVoice, Model: "qwen", Passed: 1, Total: 1}))
	got, err := s.Evals(ctx, contracts.JobRankFindings)
	must(t, err)
	e.At = Start
	same(t, "evals", []memory.EvalResult{e}, got)
}

func dismissed(t TB, s *memory.Store, _ *Clock) {
	f := finding(t, "c", "r", fact(t, "r", "k", 1))
	scan1, err := s.StartScan(ctx)
	must(t, err)
	_, err = s.RecordFindings(ctx, scan1, []contracts.Finding{f})
	must(t, err)
	must(t, s.Dismiss(ctx, f.ID))
	scan2, err := s.StartScan(ctx)
	must(t, err)
	_, err = s.RecordFindings(ctx, scan2, []contracts.Finding{f})
	must(t, err)
	got, err := s.Findings(ctx, memory.StatusDismissed)
	must(t, err)
	same(t, "dismissed", []string{f.ID}, ids(got))
	expect(t, got[0].TimesSeen == 2, "times_seen = %d, want 2", got[0].TimesSeen)
}
