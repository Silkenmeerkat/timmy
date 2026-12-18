package skills

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// readTree maps every file under dir (slash-separated, relative) to its bytes.
func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		b, err := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Claude Code reads .claude/skills; the source of truth is skills/.
func TestClaudeCodeCopyOfAuthoringSkillIsInSync(t *testing.T) {
	src := readTree(t, "../../skills/authoring-timmy-checks")
	dst := readTree(t, "../../.claude/skills/authoring-timmy-checks")
	if len(src) < 4 {
		t.Fatalf("source skill looks empty: %d files", len(src))
	}
	if diff := cmp.Diff(src, dst); diff != "" {
		t.Errorf(".claude/skills/authoring-timmy-checks is out of sync; run `cp -r skills/authoring-timmy-checks .claude/skills/` (-skills +.claude):\n%s", diff)
	}
}
