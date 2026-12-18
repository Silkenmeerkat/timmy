// Package validate is the output validator for the writing-timmy-voice skill.
// Timmy runs it on every persona write-up; the model never runs it. It adds
// no rules of its own: it calls persona.Lint, so the validator and the
// fallback lint are the same code (docs/PLAN.md WP-H).
package validate

import (
	"fmt"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/persona"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Voiced is a persona write-up plus whether its finding is serious.
type Voiced struct {
	Text    string
	Serious bool
}

// Validate returns one message per problem with output, or nil. It accepts:
// a string (non-serious text), Voiced, a map with "text" and optional
// "serious", a contracts.Story, or a contracts.StoryBatch. Stories carry no
// serious flag, so their text is linted as non-serious.
func Validate(output any) []string {
	switch v := output.(type) {
	case nil:
		return []string{"output is nil; return the write-up text"}
	case string:
		return lintText(v, false)
	case Voiced:
		return lintText(v.Text, v.Serious)
	case map[string]any:
		return validateMap(v)
	case contracts.Story:
		return lintStory(v, "")
	case contracts.StoryBatch:
		var msgs []string
		for i, s := range v.Stories {
			msgs = append(msgs, lintStory(s, fmt.Sprintf("story %d: ", i+1))...)
		}
		return msgs
	}
	return []string{fmt.Sprintf("unsupported output type %T; return a string, a map with \"text\", a Story or a StoryBatch", output)}
}

func lintText(text string, serious bool) []string {
	if strings.TrimSpace(text) == "" {
		return []string{"output text is empty; write at least one sentence that names the resource, evidence, blast radius and fix"}
	}
	return persona.Messages(persona.Lint(text, serious))
}

func validateMap(m map[string]any) []string {
	text, ok := m["text"].(string)
	if !ok {
		return []string{`output map needs a string field "text"`}
	}
	serious := false
	if raw, present := m["serious"]; present {
		if serious, ok = raw.(bool); !ok {
			return []string{`output field "serious" must be a boolean`}
		}
	}
	return lintText(text, serious)
}

func lintStory(s contracts.Story, prefix string) []string {
	var msgs []string
	for _, f := range []struct{ name, text string }{{"headline", s.Headline}, {"narrative", s.Narrative}, {"voice", s.Voice}} {
		for _, v := range persona.Messages(persona.Lint(f.text, false)) {
			msgs = append(msgs, fmt.Sprintf("%s%s: %s", prefix, f.name, v))
		}
	}
	return msgs
}
