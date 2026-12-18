package persona

import (
	"os"
	"strings"
	"testing"
)

// docs/PERSONA.md quotes sample lines as "> " blockquotes; every one must
// pass Lint (serious ones, which start with the prefix, as serious).
func TestPersonaDocSamplesPassLint(t *testing.T) {
	data, err := os.ReadFile("../../docs/PERSONA.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	var samples, serious int
	for _, line := range strings.Split(doc, "\n") {
		text, ok := strings.CutPrefix(line, "> ")
		if !ok {
			continue
		}
		samples++
		isSerious := strings.HasPrefix(text, SeriousPrefix)
		if isSerious {
			serious++
		}
		if vs := Lint(text, isSerious); len(vs) != 0 {
			t.Errorf("sample %q violates lint: %v", text, vs)
		}
	}
	if samples < 30 {
		t.Errorf("PERSONA.md has %d sample lines, want at least 30", samples)
	}
	if serious < 3 {
		t.Errorf("PERSONA.md has %d serious samples, want at least 3", serious)
	}
	if !strings.Contains(doc, "skills/writing-timmy-voice") {
		t.Error("PERSONA.md must link to the skill instead of duplicating it")
	}
}
