package router

import (
	"testing"
)

func TestScoreDraftExperiment(t *testing.T) {
	tests := []struct {
		name                 string
		parsed, passedSchema bool
		want                 float64
	}{
		{"parsed and passed Referee schema first try", true, true, 1},
		{"parsed but failed schema", true, false, 0},
		{"did not parse", false, false, 0},
		{"schema flag without parse is meaningless", false, true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ScoreDraftExperiment(tt.parsed, tt.passedSchema); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestScoreValidatedFraction(t *testing.T) {
	tests := []struct {
		name         string
		total, valid int
		want         float64
	}{
		{"all survive", 4, 4, 1},
		{"three of four", 4, 3, 0.75},
		{"none survive", 5, 0, 0},
		{"no output at all scores zero", 0, 0, 0},
		{"more valid than total is clamped", 2, 5, 1},
		{"negative valid is clamped", 2, -1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ScoreValidatedFraction(tt.total, tt.valid); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestScorePersonaVoice(t *testing.T) {
	if ScorePersonaVoice(true) != 1 || ScorePersonaVoice(false) != 0 {
		t.Error("persona score should be 1 when lint passes and 0 otherwise")
	}
}

func TestScoreRemediation(t *testing.T) {
	tests := []struct {
		parsed, refs bool
		want         float64
	}{
		{true, true, 1},
		{true, false, 0},
		{false, true, 0},
		{false, false, 0},
	}
	for _, tt := range tests {
		if got := ScoreRemediation(tt.parsed, tt.refs); got != tt.want {
			t.Errorf("ScoreRemediation(%v, %v) = %v, want %v", tt.parsed, tt.refs, got, tt.want)
		}
	}
}
