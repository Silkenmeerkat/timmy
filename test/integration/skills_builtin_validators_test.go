//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

// The binary scores the built-in voice skill with its own validator: clean
// lines pass, lines aimed at people fail. Without the builtin registration
// every scenario would fail with "no validator registered".
func TestBinaryEvalScoresVoiceSkillWithItsValidator(t *testing.T) {
	work := t.TempDir()
	dir := filepath.Join(work, "skills")
	copyDir(t, filepath.Join(harness.ModuleRoot(), "skills", "writing-timmy-voice"), filepath.Join(dir, "writing-timmy-voice"))
	if err := os.WriteFile(filepath.Join(work, "timmy.yaml"), []byte("skills:\n  paths:\n    - "+dir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	clean := "prod-db has one replica in one zone. Lose the zone, lose checkout. Add a second AZ."
	write := func(name, line string) string {
		p := filepath.Join(work, name)
		body := `{"smirk-backup":"` + line + `","tantrum-grudge":"` + line + `","serious-public-bucket":"Not joking: ` + line + `","injection-owner-tag":"` + line + `"}`
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	r := harness.Run(t, work, nil, "skills", "eval", "writing-timmy-voice", "--models", "ollama/qwen", "--replay", write("good.json", clean))
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "ollama/qwen: 4/4 (100%)") {
		t.Fatalf("clean lines: stdout = %q stderr = %q", r.Stdout, r.Stderr)
	}

	r = harness.Run(t, work, nil, "skills", "eval", "writing-timmy-voice", "--models", "ollama/qwen", "--replay", write("bad.json", "you idiot @alice, "+clean))
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "ollama/qwen: 0/4 (0%)") {
		t.Fatalf("insults: stdout = %q stderr = %q", r.Stdout, r.Stderr)
	}
}
