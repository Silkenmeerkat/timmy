package router

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestEvalResultsEligibilityThreshold(t *testing.T) {
	in := strings.Join([]string{
		`{"skill":"s","job":"persona_voice","model":"exact","passed":4,"total":5}`,
		`{"skill":"s","job":"persona_voice","model":"below","passed":7,"total":10}`,
		`{"skill":"s","job":"persona_voice","model":"perfect","passed":10,"total":10}`,
	}, "\n")
	q, err := LoadEvalResults(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	for model, want := range map[string]bool{"exact": true, "below": false, "perfect": true, "unknown": false} {
		if got := q.Eligible(contracts.JobPersonaVoice, model); got != want {
			t.Errorf("Eligible(%q) = %v, want %v", model, got, want)
		}
	}
	if q.Eligible(contracts.JobRemediation, "perfect") {
		t.Error("qualification for one job must not carry over to another")
	}
}

func TestEvalResultsLatestLineWins(t *testing.T) {
	in := `{"skill":"s","job":"persona_voice","model":"m","passed":0,"total":5}
{"skill":"s","job":"persona_voice","model":"m","passed":5,"total":5}
`
	q, _ := LoadEvalResults(strings.NewReader(in))
	if !q.Eligible(contracts.JobPersonaVoice, "m") {
		t.Error("a later passing run should supersede an earlier failing one")
	}
	in += `{"skill":"s","job":"persona_voice","model":"m","passed":1,"total":5}` + "\n"
	q, _ = LoadEvalResults(strings.NewReader(in))
	if q.Eligible(contracts.JobPersonaVoice, "m") {
		t.Error("a later failing run should supersede an earlier passing one")
	}
}

func TestEvalResultsAddIsUsableDirectly(t *testing.T) {
	q := NewEvalResults()
	if q.Eligible(contracts.JobRemediation, "m") {
		t.Fatal("empty results must qualify nobody")
	}
	if err := q.Add(EvalResult{Skill: "s", Job: contracts.JobRemediation, Model: "m", Passed: 1, Total: 1}); err != nil {
		t.Fatal(err)
	}
	if !q.Eligible(contracts.JobRemediation, "m") {
		t.Fatal("model should be eligible after a passing result")
	}
}

func TestEvalResultsErrors(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"not json", "oops", "line 1"},
		{"unknown field", `{"skill":"s","job":"persona_voice","model":"m","passed":1,"total":1,"pass_rate":1}`, "line 1"},
		{"unknown job", `{"skill":"s","job":"bogus","model":"m","passed":1,"total":1}`, "job"},
		{"empty model", `{"skill":"s","job":"persona_voice","model":"","passed":1,"total":1}`, "model"},
		{"zero total", `{"skill":"s","job":"persona_voice","model":"m","passed":0,"total":0}`, "total"},
		{"passed over total", `{"skill":"s","job":"persona_voice","model":"m","passed":3,"total":2}`, "passed"},
		{"negative passed", `{"skill":"s","job":"persona_voice","model":"m","passed":-1,"total":2}`, "passed"},
		{"error carries line number", "\n" + `{"skill":"s","job":"bogus","model":"m","passed":1,"total":1}`, "line 2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadEvalResults(strings.NewReader(tt.in))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestLoadEvalResultsFixture(t *testing.T) {
	q, err := LoadEvalResultsFile("../../../test/fixtures/router/eval_results.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"anthropic/claude-sonnet": true,
		"ollama/qwen3-coder":      true, // 8/10 is exactly the pass-rate bar
		"openai/tiny":             false,
	}
	for model, ok := range want {
		if got := q.Eligible(contracts.JobDraftExperiment, model); got != ok {
			t.Errorf("draft_experiment %s eligible = %v, want %v", model, got, ok)
		}
	}
	if q.Eligible(contracts.JobChainStories, "ollama/qwen3-coder") {
		t.Error("7/10 on chain_stories must not qualify")
	}
}

func TestLoadEvalResultsFileMissing(t *testing.T) {
	if _, err := LoadEvalResultsFile("does-not-exist.jsonl"); err == nil {
		t.Fatal("want an error for a missing file")
	}
}

func TestAllowAllQualifiesEveryone(t *testing.T) {
	if !(AllowAll{}).Eligible(contracts.JobRemediation, "anything") {
		t.Fatal("AllowAll must qualify every model")
	}
}
