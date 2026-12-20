//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

// docs/CHECKS.md is generated: it is exactly the output of
// `timmy checks list --format md`. Regenerate it with
//
//	go run ./cmd/timmy checks list --format md > docs/CHECKS.md
func TestDocsChecksUpToDate(t *testing.T) {
	r := harness.Run(t, t.TempDir(), nil, "checks", "list", "--format", "md")
	harness.WantCode(t, r, 0)
	want, err := os.ReadFile(filepath.Join(harness.ModuleRoot(), "docs", "CHECKS.md"))
	if err != nil {
		t.Fatalf("docs/CHECKS.md: %v", err)
	}
	if diff := cmp.Diff(r.Stdout, string(want)); diff != "" {
		t.Fatalf("docs/CHECKS.md is out of date (-binary +file); regenerate it:\n%s", diff)
	}
}

// The sample timmy.yaml in the README must load: it is copied out of the
// first yaml block that mentions "level:".
func TestDocsReadmeConfigParses(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(harness.ModuleRoot(), "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(data), "```yaml\n")
	if !ok {
		t.Fatal("README.md has no yaml block")
	}
	block, _, ok := strings.Cut(rest, "```")
	if !ok {
		t.Fatal("README.md yaml block is not closed")
	}
	if _, err := config.Parse([]byte(block)); err != nil {
		t.Fatalf("README timmy.yaml does not parse: %v\n%s", err, block)
	}
}

// Every command line the README tells people to run exists in the binary.
func TestDocsReadmeCommandsExist(t *testing.T) {
	for _, args := range [][]string{{"scan", "--help"}, {"report", "--help"}, {"checks", "list", "--help"}, {"grounded", "--help"}, {"skills", "lint", "--help"}} {
		harness.WantCode(t, harness.Run(t, t.TempDir(), nil, args...), 0)
	}
}
