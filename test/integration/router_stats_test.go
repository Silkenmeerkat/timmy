//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

func routerFixture(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(harness.ModuleRoot(), "test", "fixtures", "router", name)
}

func TestModelsStatsPrintsFavoriteBrains(t *testing.T) {
	r := harness.Run(t, t.TempDir(), nil, "models", "stats", "--outcomes", routerFixture(t, "outcomes.jsonl"))
	harness.WantCode(t, r, 0)
	for _, want := range []string{
		"Timmy's favorite brains",
		"persona_voice",
		"draft_experiment",
		"anthropic/claude-sonnet  10    0.91     0.91    0.84    0.0200        2545",
		"openai/tiny              10    0.36     0.36    0.38    0.0010        945",
	} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("stdout missing %q:\n%s", want, r.Stdout)
		}
	}
	if strings.Index(r.Stdout, "anthropic/claude-sonnet") > strings.Index(r.Stdout, "openai/tiny") {
		t.Errorf("best model should be listed first:\n%s", r.Stdout)
	}
}

func TestModelsStatsHonoursRouterConfig(t *testing.T) {
	dir := t.TempDir()
	cfg := "llm:\n  router:\n    window: 2\n"
	if err := os.WriteFile(filepath.Join(dir, "timmy.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	r := harness.Run(t, dir, nil, "models", "stats", "--outcomes", routerFixture(t, "outcomes.jsonl"))
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "anthropic/claude-sonnet  2     ") {
		t.Errorf("window from timmy.yaml not applied:\n%s", r.Stdout)
	}
}

func TestModelsStatsRequiresOutcomesAndReportsBadFiles(t *testing.T) {
	dir := t.TempDir()
	r := harness.Run(t, dir, nil, "models", "stats")
	harness.WantCode(t, r, 1)
	if !strings.Contains(r.Stderr, "outcomes") {
		t.Errorf("stderr = %q", r.Stderr)
	}

	bad := filepath.Join(dir, "bad.jsonl")
	if err := os.WriteFile(bad, []byte("{\"job\":\"nope\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r = harness.Run(t, dir, nil, "models", "stats", "--outcomes", bad)
	harness.WantCode(t, r, 1)
	if !strings.Contains(r.Stderr, "line 1") {
		t.Errorf("stderr = %q", r.Stderr)
	}
}

func TestModelsStatsIsNoLongerAStubAndRespectsKillSwitch(t *testing.T) {
	dir := t.TempDir()
	harness.WantCode(t, harness.Run(t, dir, nil, "grounded"), 0)
	r := harness.Run(t, dir, nil, "models", "stats", "--outcomes", routerFixture(t, "outcomes.jsonl"))
	harness.WantCode(t, r, 3)
}
