//go:build integration

package integration

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

// With no check packs linked in yet, `checks list` must still succeed and
// print a well-formed empty listing in every format.

func TestBinaryChecksListTable(t *testing.T) {
	r := harness.Run(t, t.TempDir(), nil, "checks", "list")
	harness.WantCode(t, r, 0)
	if !strings.HasPrefix(r.Stdout, "ID") || !strings.Contains(r.Stdout, "SEVERITY") || !strings.Contains(r.Stdout, "PROVIDER") {
		t.Fatalf("stdout = %q", r.Stdout)
	}
}

func TestBinaryChecksListMarkdown(t *testing.T) {
	r := harness.Run(t, t.TempDir(), nil, "checks", "list", "--format", "md")
	harness.WantCode(t, r, 0)
	if !strings.HasPrefix(r.Stdout, "| ID | Severity | Title | Provider |\n|---|---|---|---|\n") {
		t.Fatalf("stdout = %q", r.Stdout)
	}
}

func TestBinaryChecksListJSON(t *testing.T) {
	r := harness.Run(t, t.TempDir(), nil, "checks", "list", "--format", "json")
	harness.WantCode(t, r, 0)
	var rows []map[string]string
	if err := json.Unmarshal([]byte(r.Stdout), &rows); err != nil {
		t.Fatalf("invalid json %q: %v", r.Stdout, err)
	}
	for _, row := range rows {
		for _, k := range []string{"id", "severity", "title", "provider"} {
			if row[k] == "" {
				t.Errorf("row %v missing %q", row, k)
			}
		}
	}
}

func TestBinaryChecksListRejectsUnknownFormat(t *testing.T) {
	r := harness.Run(t, t.TempDir(), nil, "checks", "list", "--format", "xml")
	harness.WantCode(t, r, 1)
	if !strings.Contains(r.Stderr, `unknown format "xml"`) {
		t.Fatalf("stderr = %q", r.Stderr)
	}
}

func TestBinaryChecksListWorksWithConfig(t *testing.T) {
	// The real command, not the M0 stub (which exits 4).
	r := harness.Run(t, t.TempDir(), nil, "checks", "list")
	if r.Code == 4 {
		t.Fatal("checks list is still the not-implemented stub")
	}
}
