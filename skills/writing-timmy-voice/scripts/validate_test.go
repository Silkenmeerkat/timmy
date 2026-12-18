package validate

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/persona"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		output any
		want   []string // substrings that must appear in the single message (none = valid)
	}{
		{"clean string", "Your backups are a rumor. Set retention to 7 days.", nil},
		{"insult string", "What an idiot config.", []string{"idiot"}},
		{"handle string", "Ask @dave.", []string{"@dave"}},
		{"empty string", "  ", []string{"empty"}},
		{"serious ok", Voiced{Text: "Not joking: public bucket. Block it.", Serious: true}, nil},
		{"serious missing prefix", Voiced{Text: "Public bucket.", Serious: true}, []string{"Not joking:"}},
		{"voiced not serious", Voiced{Text: "lol public bucket"}, nil},
		{"voiced empty", Voiced{Serious: true}, []string{"empty"}},
		{"map ok", map[string]any{"text": "Not joking: x.", "serious": true}, nil},
		{"map serious bad", map[string]any{"text": "x", "serious": true}, []string{"Not joking:"}},
		{"map no serious key", map[string]any{"text": "fine line"}, nil},
		{"map missing text", map[string]any{"serious": true}, []string{`"text"`}},
		{"map text wrong type", map[string]any{"text": 3}, []string{`"text"`}},
		{"map serious wrong type", map[string]any{"text": "ok", "serious": "yes"}, []string{`"serious"`}},
		{"story clean", contracts.Story{Headline: "Backups missing", Narrative: "Plain.", Voice: "Rumor."}, nil},
		{"story bad voice", contracts.Story{Headline: "ok", Narrative: "ok", Voice: "idiot"}, []string{"voice", "idiot"}},
		{"story bad headline", contracts.Story{Headline: "@dave", Narrative: "ok", Voice: "ok"}, []string{"headline", "@dave"}},
		{"story bad narrative", contracts.Story{Headline: "ok", Narrative: "stupid", Voice: "ok"}, []string{"narrative", "stupid"}},
		{"batch", contracts.StoryBatch{Stories: []contracts.Story{{Headline: "ok"}, {Voice: "moron"}}}, []string{"story 2", "voice", "moron"}},
		{"unsupported", 42, []string{"int"}},
		{"nil", nil, []string{"nil"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Validate(tc.output)
			wantN := 0
			if len(tc.want) > 0 {
				wantN = 1
			}
			if len(got) != wantN {
				t.Fatalf("messages = %q, want %d containing %q", got, wantN, tc.want)
			}
			for _, w := range tc.want {
				if !strings.Contains(got[0], w) {
					t.Errorf("message = %q, want it to contain %q", got[0], w)
				}
			}
		})
	}
}

// The validator and the lint are the same code: a text's messages must be
// exactly persona.Lint's.
func TestValidateIsPersonaLint(t *testing.T) {
	text := "You people are idiots @dave"
	got := Validate(text)
	want := persona.Messages(persona.Lint(text, false))
	if strings.Join(got, "|") != strings.Join(want, "|") || len(got) == 0 {
		t.Errorf("Validate = %q, persona.Lint = %q", got, want)
	}
	got = Validate(Voiced{Text: text, Serious: true})
	want = persona.Messages(persona.Lint(text, true))
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("serious: Validate = %q, persona.Lint = %q", got, want)
	}
}

var outputLine = regexp.MustCompile(`(?m)^Output: (.+)$`)

func TestSkillExamplesPassValidator(t *testing.T) {
	for _, file := range []string{"ATTITUDES.md", "SERIOUS.md"} {
		data, err := os.ReadFile("../" + file)
		if err != nil {
			t.Fatal(err)
		}
		matches := outputLine.FindAllStringSubmatch(string(data), -1)
		if len(matches) < 3 {
			t.Errorf("%s has %d Output examples, want at least 3", file, len(matches))
		}
		for _, m := range matches {
			text := m[1]
			serious := strings.HasPrefix(text, persona.SeriousPrefix) || file == "SERIOUS.md"
			if msgs := Validate(Voiced{Text: text, Serious: serious}); len(msgs) != 0 {
				t.Errorf("%s example %q fails: %v", file, text, msgs)
			}
		}
	}
}

func TestAttitudesHasThreePairsPerLevel(t *testing.T) {
	data, err := os.ReadFile("../ATTITUDES.md")
	if err != nil {
		t.Fatal(err)
	}
	sections := strings.Split(string(data), "\n## Level ")[1:]
	if len(sections) != 3 {
		t.Fatalf("ATTITUDES.md has %d level sections, want 3", len(sections))
	}
	for i, s := range sections {
		if n := len(outputLine.FindAllString(s, -1)); n < 3 {
			t.Errorf("level %d has %d Output examples, want at least 3", i+1, n)
		}
		if n := strings.Count(s, "\nInput: "); n < 3 {
			t.Errorf("level %d has %d Input examples, want at least 3", i+1, n)
		}
	}
}
