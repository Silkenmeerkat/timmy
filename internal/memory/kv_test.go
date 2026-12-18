package memory

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestCacheMissThenHitThenOverwrite(t *testing.T) {
	s, _ := newTestStore(t)
	if v, ok, err := s.CacheGet(ctx, "k"); err != nil || ok || v != "" {
		t.Fatalf("miss = %q, %v, %v", v, ok, err)
	}
	if err := s.CachePut(ctx, "k", "first"); err != nil {
		t.Fatal(err)
	}
	if err := s.CachePut(ctx, "other", "x"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s.CacheGet(ctx, "k"); err != nil || !ok || v != "first" {
		t.Fatalf("hit = %q, %v, %v", v, ok, err)
	}
	if err := s.CachePut(ctx, "k", "second"); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := s.CacheGet(ctx, "k"); v != "second" {
		t.Fatalf("overwrite = %q", v)
	}
	if v, _, _ := s.CacheGet(ctx, "other"); v != "x" {
		t.Fatalf("other key disturbed: %q", v)
	}
}

func TestCacheSurvivesReopen(t *testing.T) {
	url := "sqlite://" + filepath.Join(t.TempDir(), "reopen.db")
	s, err := Open(ctx, url, &testClock{now: t0})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.CachePut(ctx, "k", "v with ünïcode and \n newlines")
	_ = s.Close()
	s2, err := Open(ctx, url, &testClock{now: t0})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if v, ok, _ := s2.CacheGet(ctx, "k"); !ok || v != "v with ünïcode and \n newlines" {
		t.Fatalf("after reopen = %q, %v", v, ok)
	}
}

func outcome(job contracts.JobType, model string, success float64) contracts.Outcome {
	return contracts.Outcome{Job: job, Model: model, Success: success, CostUSD: 0.01, LatencyMS: 250}
}

func TestOutcomesWindowAndJobFilter(t *testing.T) {
	s, clk := newTestStore(t)
	rec := func(o contracts.Outcome) {
		t.Helper()
		if err := s.RecordOutcome(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	rec(outcome(contracts.JobRankFindings, "old", 0.1))
	clk.advance(2 * time.Hour)
	rec(outcome(contracts.JobRankFindings, "edge", 0.5))
	rec(outcome(contracts.JobChainStories, "other-job", 0.7))
	clk.advance(30 * time.Minute)
	rec(outcome(contracts.JobRankFindings, "recent", 0.9))

	models := func(os []contracts.Outcome) []string {
		var out []string
		for _, o := range os {
			out = append(out, o.Model)
		}
		return out
	}
	got, err := s.Outcomes(ctx, contracts.JobRankFindings, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// "edge" was recorded exactly window ago: the window is inclusive.
	if diff := cmp.Diff([]string{"edge", "recent"}, models(got)); diff != "" {
		t.Fatalf("windowed (-want +got):\n%s", diff)
	}
	got, _ = s.Outcomes(ctx, contracts.JobRankFindings, 10*time.Minute)
	if diff := cmp.Diff([]string{"recent"}, models(got)); diff != "" {
		t.Fatalf("10m (-want +got):\n%s", diff)
	}
	all, _ := s.Outcomes(ctx, contracts.JobRankFindings, 0)
	if diff := cmp.Diff([]string{"old", "edge", "recent"}, models(all)); diff != "" {
		t.Fatalf("no window = everything (-want +got):\n%s", diff)
	}
	if got[0] != outcome(contracts.JobRankFindings, "recent", 0.9) {
		t.Errorf("outcome fields not preserved: %+v", got[0])
	}
}

func TestRecordOutcomeRejectsInvalid(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.RecordOutcome(ctx, contracts.Outcome{Job: "bogus", Model: "m"}); err == nil {
		t.Fatal("invalid outcome accepted")
	}
	if got, _ := s.Outcomes(ctx, "bogus", 0); len(got) != 0 {
		t.Fatalf("invalid outcome stored: %v", got)
	}
}

func TestEvalsPerJob(t *testing.T) {
	s, clk := newTestStore(t)
	a := EvalResult{Job: contracts.JobRankFindings, Model: "qwen", Score: 0.95, Passed: true}
	b := EvalResult{Job: contracts.JobRankFindings, Model: "tiny", Score: 0.4, Passed: false}
	c := EvalResult{Job: contracts.JobPersonaVoice, Model: "qwen", Score: 1, Passed: true}
	for _, e := range []EvalResult{a, b, c} {
		if err := s.RecordEval(ctx, e); err != nil {
			t.Fatal(err)
		}
		clk.advance(time.Minute)
	}
	got, err := s.Evals(ctx, contracts.JobRankFindings)
	if err != nil {
		t.Fatal(err)
	}
	a.At, b.At = t0, t0.Add(time.Minute)
	if diff := cmp.Diff([]EvalResult{a, b}, got); diff != "" {
		t.Fatalf("evals (-want +got):\n%s", diff)
	}
	none, _ := s.Evals(ctx, contracts.JobRemediation)
	if len(none) != 0 {
		t.Fatalf("evals for unrelated job: %v", none)
	}
}

func TestRecordEvalRejectsInvalid(t *testing.T) {
	s, _ := newTestStore(t)
	bad := map[string]EvalResult{
		"unknown job": {Job: "x", Model: "m", Score: 0.5},
		"no model":    {Job: contracts.JobRankFindings, Score: 0.5},
		"score high":  {Job: contracts.JobRankFindings, Model: "m", Score: 1.1},
		"score low":   {Job: contracts.JobRankFindings, Model: "m", Score: -0.1},
	}
	for name, e := range bad {
		if err := s.RecordEval(ctx, e); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	ok := EvalResult{Job: contracts.JobRankFindings, Model: "m", Score: 1}
	if err := s.RecordEval(ctx, ok); err != nil {
		t.Errorf("score 1 rejected: %v", err)
	}
	ok.Score = 0
	if err := s.RecordEval(ctx, ok); err != nil {
		t.Errorf("score 0 rejected: %v", err)
	}
}

func TestKVFailuresSurface(t *testing.T) {
	ops := map[string]struct {
		setup func(*Store)
		op    func(*Store) error
	}{
		"CacheGet": {func(s *Store) { _ = s.CachePut(ctx, "k", "v") }, func(s *Store) error { _, _, err := s.CacheGet(ctx, "k"); return err }},
		"CachePut": {nil, func(s *Store) error { return s.CachePut(ctx, "k", "v") }},
		"RecordOutcome": {nil, func(s *Store) error {
			return s.RecordOutcome(ctx, outcome(contracts.JobRankFindings, "m", 1))
		}},
		"Outcomes": {func(s *Store) { _ = s.RecordOutcome(ctx, outcome(contracts.JobRankFindings, "m", 1)) }, func(s *Store) error {
			_, err := s.Outcomes(ctx, contracts.JobRankFindings, 10*time.Minute)
			return err
		}},
		"RecordEval": {nil, func(s *Store) error {
			return s.RecordEval(ctx, EvalResult{Job: contracts.JobRankFindings, Model: "m", Score: 1})
		}},
		"Evals": {func(s *Store) {
			_ = s.RecordEval(ctx, EvalResult{Job: contracts.JobRankFindings, Model: "m", Score: 1})
		}, func(s *Store) error { _, err := s.Evals(ctx, contracts.JobRankFindings); return err }},
	}
	for name, tc := range ops {
		t.Run(name, func(t *testing.T) {
			if steps := sweepFailures(t, tc.setup, tc.op); steps == 0 {
				t.Fatal("operation performed no database steps")
			}
		})
	}
}
