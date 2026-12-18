package router

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func outcome(job contracts.JobType, model string, success float64) contracts.Outcome {
	return contracts.Outcome{Job: job, Model: model, Success: success}
}

func TestMemoryStoreRecentReturnsLastNOldestFirst(t *testing.T) {
	s := NewMemoryStore()
	for _, v := range []float64{0.1, 0.2, 0.3, 0.4} {
		if err := s.Record(outcome(contracts.JobPersonaVoice, "m", v)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Recent(contracts.JobPersonaVoice, "m", 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []contracts.Outcome{
		outcome(contracts.JobPersonaVoice, "m", 0.2),
		outcome(contracts.JobPersonaVoice, "m", 0.3),
		outcome(contracts.JobPersonaVoice, "m", 0.4),
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Recent mismatch (-want +got):\n%s", diff)
	}
}

func TestMemoryStoreRecentWithFewerThanN(t *testing.T) {
	s := NewMemoryStore()
	_ = s.Record(outcome(contracts.JobPersonaVoice, "m", 0.5))
	got, _ := s.Recent(contracts.JobPersonaVoice, "m", 50)
	if len(got) != 1 {
		t.Errorf("got %d outcomes, want 1", len(got))
	}
}

func TestMemoryStoreRecentNonPositiveN(t *testing.T) {
	s := NewMemoryStore()
	_ = s.Record(outcome(contracts.JobPersonaVoice, "m", 0.5))
	for _, n := range []int{0, -3} {
		got, err := s.Recent(contracts.JobPersonaVoice, "m", n)
		if err != nil || len(got) != 0 {
			t.Errorf("n=%d: got %v, %v; want nothing", n, got, err)
		}
	}
}

func TestMemoryStoreSeparatesJobsAndModels(t *testing.T) {
	s := NewMemoryStore()
	_ = s.Record(outcome(contracts.JobPersonaVoice, "a", 0.1))
	_ = s.Record(outcome(contracts.JobPersonaVoice, "b", 0.2))
	_ = s.Record(outcome(contracts.JobRemediation, "a", 0.3))
	got, _ := s.Recent(contracts.JobPersonaVoice, "a", 10)
	if len(got) != 1 || got[0].Success != 0.1 {
		t.Errorf("got %v", got)
	}
}

func TestMemoryStoreRejectsInvalidOutcome(t *testing.T) {
	s := NewMemoryStore()
	err := s.Record(contracts.Outcome{Job: "nope", Model: "m"})
	if err == nil || !strings.Contains(err.Error(), "job") {
		t.Fatalf("err = %v, want a job validation error", err)
	}
	if got, _ := s.Recent("nope", "m", 5); len(got) != 0 {
		t.Errorf("invalid outcome was stored: %v", got)
	}
}

func TestMemoryStoreRecentReturnsACopy(t *testing.T) {
	s := NewMemoryStore()
	_ = s.Record(outcome(contracts.JobPersonaVoice, "m", 0.5))
	got, _ := s.Recent(contracts.JobPersonaVoice, "m", 5)
	got[0].Success = 0.9
	again, _ := s.Recent(contracts.JobPersonaVoice, "m", 5)
	if again[0].Success != 0.5 {
		t.Errorf("store was mutated through the returned slice: %v", again[0].Success)
	}
}

func TestLoadOutcomes(t *testing.T) {
	in := `{"job":"persona_voice","model":"a","success":0.5,"cost_usd":0.01,"latency_ms":10}

{"job":"remediation","model":"b","success":1,"cost_usd":0,"latency_ms":0}
`
	got, err := LoadOutcomes(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := []contracts.Outcome{
		{Job: contracts.JobPersonaVoice, Model: "a", Success: 0.5, CostUSD: 0.01, LatencyMS: 10},
		{Job: contracts.JobRemediation, Model: "b", Success: 1},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("LoadOutcomes mismatch (-want +got):\n%s", diff)
	}
}

func TestLoadOutcomesErrors(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"not json", "{\n", "line 1"},
		{"unknown field", `{"job":"persona_voice","model":"a","success":1,"cost_usd":0,"latency_ms":0,"extra":1}`, "line 1"},
		{"invalid outcome on line 3", "\n\n" + `{"job":"persona_voice","model":"","success":1}`, "line 3"},
		{"trailing garbage", `{"job":"persona_voice","model":"a","success":1} x`, "line 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadOutcomes(strings.NewReader(tt.in))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestLoadOutcomesFixture(t *testing.T) {
	got, err := LoadOutcomesFile("../../../test/fixtures/router/outcomes.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 38 {
		t.Errorf("got %d outcomes, want 38", len(got))
	}
}

func TestLoadOutcomesFileMissing(t *testing.T) {
	if _, err := LoadOutcomesFile("does-not-exist.jsonl"); err == nil {
		t.Fatal("want an error for a missing file")
	}
}

func TestLoadOutcomesRejectsAbsurdlyLongLines(t *testing.T) {
	_, err := LoadOutcomes(strings.NewReader(strings.Repeat("x", maxLineBytes+10)))
	if err == nil {
		t.Fatal("want an error for a line longer than the limit")
	}
}
