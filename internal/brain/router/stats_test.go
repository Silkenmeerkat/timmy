package router

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestScoreboardRanksModelsPerJob(t *testing.T) {
	cfg := config.Router{Window: 10, CostWeight: 0.5}
	outcomes := []contracts.Outcome{
		{Job: contracts.JobRemediation, Model: "slow", Success: 1, CostUSD: 0, LatencyMS: 3000},
		{Job: contracts.JobRemediation, Model: "slow", Success: 0, CostUSD: 0, LatencyMS: 1000},
		{Job: contracts.JobRemediation, Model: "pricey", Success: 1, CostUSD: CostScaleUSD, LatencyMS: 500},
		{Job: contracts.JobPersonaVoice, Model: "only", Success: 1},
		{Job: contracts.JobRemediation, Model: "aaa-tie", Success: 1, CostUSD: CostScaleUSD, LatencyMS: 500},
	}
	got := Scoreboard(outcomes, cfg)
	want := []JobBoard{
		{Job: contracts.JobPersonaVoice, Rows: []Row{
			{Model: "only", Runs: 1, Success: 1, Reward: 1, Belief: 2.0 / 3, AvgCostUSD: 0, AvgLatencyMS: 0},
		}},
		{Job: contracts.JobRemediation, Rows: []Row{
			// A dead heat at belief 0.5 for all three, so name order decides.
			{Model: "aaa-tie", Runs: 1, Success: 1, Reward: 0.5, Belief: 1.5 / 3, AvgCostUSD: CostScaleUSD, AvgLatencyMS: 500},
			{Model: "pricey", Runs: 1, Success: 1, Reward: 0.5, Belief: 1.5 / 3, AvgCostUSD: CostScaleUSD, AvgLatencyMS: 500},
			{Model: "slow", Runs: 2, Success: 0.5, Reward: 0.5, Belief: 0.5, AvgCostUSD: 0, AvgLatencyMS: 2000},
		}},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateApprox(0, 1e-9)); diff != "" {
		t.Errorf("Scoreboard mismatch (-want +got):\n%s", diff)
	}
}

func TestScoreboardOnlyCountsTheWindow(t *testing.T) {
	var outcomes []contracts.Outcome
	for i := 0; i < 5; i++ {
		outcomes = append(outcomes, contracts.Outcome{Job: job, Model: "m", Success: 0})
	}
	outcomes = append(outcomes, contracts.Outcome{Job: job, Model: "m", Success: 1}, contracts.Outcome{Job: job, Model: "m", Success: 1})
	got := Scoreboard(outcomes, config.Router{Window: 2})
	if r := got[0].Rows[0]; r.Runs != 2 || r.Success != 1 {
		t.Errorf("row = %+v, want the last 2 outcomes only", r)
	}
}

func TestScoreboardEmpty(t *testing.T) {
	if got := Scoreboard(nil, config.Router{Window: 5}); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func runModels(t *testing.T, cfg config.Config, args ...string) (stdout string, err error) {
	t.Helper()
	var out bytes.Buffer
	d := &cli.Deps{Config: cfg, Stdout: &out, Stderr: &out}
	cmd := newModelsCmd(d)
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	err = cmd.Execute()
	return out.String(), err
}

const fixture = "../../../test/fixtures/router/outcomes.jsonl"

func TestModelsStatsPrintsTheScoreboard(t *testing.T) {
	out, err := runModels(t, config.Default(), "stats", "--outcomes", fixture)
	if err != nil {
		t.Fatal(err)
	}
	want := `Timmy's favorite brains

persona_voice
MODEL                    RUNS  SUCCESS  REWARD  BELIEF  AVG_COST_USD  AVG_LATENCY_MS
anthropic/claude-sonnet  10    0.91     0.91    0.84    0.0200        2545
ollama/qwen3-coder       10    0.76     0.76    0.72    0.0000        6045
openai/tiny              10    0.36     0.36    0.38    0.0010        945

draft_experiment
MODEL                    RUNS  SUCCESS  REWARD  BELIEF  AVG_COST_USD  AVG_LATENCY_MS
anthropic/claude-sonnet  4     1.00     1.00    0.83    0.0200        5000
ollama/qwen3-coder       4     0.75     0.75    0.67    0.0000        12000
`
	if diff := cmp.Diff(want, out); diff != "" {
		t.Errorf("output mismatch (-want +got):\n%s", diff)
	}
}

func TestModelsStatsUsesConfiguredWeightsAndWindow(t *testing.T) {
	cfg := config.Default()
	cfg.LLM.Router.Window = 2
	cfg.LLM.Router.CostWeight = 1
	out, err := runModels(t, cfg, "stats", "--outcomes", fixture)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "anthropic/claude-sonnet  2     ") {
		t.Errorf("window of 2 not applied:\n%s", out)
	}
	// Sonnet costs 0.02 per call = 0.4 of the cost scale, so with weight 1
	// its reward drops from 1.00 to 0.60 on draft_experiment.
	if !strings.Contains(out, "1.00     0.60") {
		t.Errorf("cost weight not applied:\n%s", out)
	}
}

func TestModelsStatsWithNoOutcomes(t *testing.T) {
	empty := t.TempDir() + "/empty.jsonl"
	if err := writeFile(empty, "\n"); err != nil {
		t.Fatal(err)
	}
	out, err := runModels(t, config.Default(), "stats", "--outcomes", empty)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Timmy hasn't tried any brains yet.") {
		t.Errorf("output = %q", out)
	}
}

func TestModelsStatsErrors(t *testing.T) {
	bad := t.TempDir() + "/bad.jsonl"
	_ = writeFile(bad, "not json\n")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"flag is required", []string{"stats"}, "outcomes"},
		{"missing file", []string{"stats", "--outcomes", "/nonexistent/x.jsonl"}, "x.jsonl"},
		{"corrupt file", []string{"stats", "--outcomes", bad}, "line 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := runModels(t, config.Default(), tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("pipe closed") }

func TestModelsStatsReportsWriteFailures(t *testing.T) {
	d := &cli.Deps{Config: config.Default(), Stdout: failingWriter{}, Stderr: failingWriter{}}
	cmd := newModelsCmd(d)
	cmd.SetArgs([]string{"stats", "--outcomes", fixture})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "pipe closed") {
		t.Fatalf("err = %v, want the write error", err)
	}
}
