package builtin_test

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/skills"
	_ "github.com/Silkenmeerkat/timmy/internal/skills/builtin"
)

// The built-in job skills must have their validators registered, or every
// LLM output for them fails closed with "no validator registered".
func TestBuiltinValidatorsAreRegistered(t *testing.T) {
	l := skills.NewLoader()
	for _, tc := range []struct {
		skill string
		bad   any
	}{
		{"writing-timmy-voice", "you idiot, @alice broke prod-db again"},
		{"drafting-chaos-experiments", map[string]any{"action": "rds.delete_snapshot"}},
		{"ranking-resilience-findings", map[string]any{"stories": []any{}}},
		{"writing-remediations", map[string]any{"format": "terraform"}},
	} {
		msgs := l.Validate(tc.skill, tc.bad)
		if len(msgs) == 0 {
			t.Errorf("%s: bad output passed validation", tc.skill)
			continue
		}
		for _, m := range msgs {
			if strings.Contains(m, "no validator registered") {
				t.Errorf("%s: %s", tc.skill, m)
			}
		}
	}
}

func TestVoiceValidatorAcceptsCleanLine(t *testing.T) {
	l := skills.NewLoader()
	line := "prod-db has one replica in one zone. If that zone sneezes, checkout is gone. Add a second AZ."
	if msgs := l.Validate("writing-timmy-voice", line); len(msgs) != 0 {
		t.Fatalf("clean line rejected: %v", msgs)
	}
}
