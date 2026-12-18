//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

func skillFixtures() string {
	return filepath.Join(harness.ModuleRoot(), "test", "fixtures", "skills", "testdata")
}

func TestSkillsLintPassesOverTheRealSkills(t *testing.T) {
	root := filepath.Join(harness.ModuleRoot(), "skills")
	r := harness.Run(t, t.TempDir(), nil, "skills", "lint", "--path", root)
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "skills lint: ok") {
		t.Errorf("stdout = %q", r.Stdout)
	}
}

func TestSkillsLintPassesOverTheEmbeddedSkills(t *testing.T) {
	r := harness.Run(t, t.TempDir(), nil, "skills", "lint")
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "skills lint: ok") {
		t.Errorf("stdout = %q", r.Stdout)
	}
}

func TestSkillsLintPassesOverPassingFixtures(t *testing.T) {
	for _, d := range []string{"pass", "pass-job"} {
		r := harness.Run(t, t.TempDir(), nil, "skills", "lint", "--path", filepath.Join(skillFixtures(), d))
		harness.WantCode(t, r, 0)
	}
}

func TestSkillsLintFailsEachFailingFixtureWithItsRule(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join(skillFixtures(), "fail"))
	if err != nil {
		t.Fatal(err)
	}
	warningOnly := map[string]bool{"name-gerund": true, "body-long": true}
	for _, e := range entries {
		rule := e.Name()
		t.Run(rule, func(t *testing.T) {
			r := harness.Run(t, t.TempDir(), nil, "skills", "lint", "--path", filepath.Join(skillFixtures(), "fail", rule))
			want := 1
			if warningOnly[rule] {
				want = 0
			}
			harness.WantCode(t, r, want)
			if !strings.Contains(r.Stdout, "["+rule+"]") {
				t.Errorf("stdout does not name rule %q:\n%s", rule, r.Stdout)
			}
			if want == 1 && !strings.Contains(r.Stderr, "lint failed") {
				t.Errorf("stderr = %q", r.Stderr)
			}
		})
	}
}

func TestSkillsLintReadsExtraPathsFromConfig(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(skillFixtures(), "fail", "link-broken")
	cfg := "skills:\n  paths:\n    - " + bad + "\n    - " + filepath.Join(dir, "does-not-exist") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "timmy.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	r := harness.Run(t, dir, nil, "skills", "lint")
	harness.WantCode(t, r, 1)
	if !strings.Contains(r.Stdout, "[link-broken]") || !strings.Contains(r.Stdout, "MISSING.md") {
		t.Errorf("stdout = %q", r.Stdout)
	}
}
