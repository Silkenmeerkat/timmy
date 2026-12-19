//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

func TestBinaryVersionAndHelp(t *testing.T) {
	dir := t.TempDir()
	r := harness.Run(t, dir, nil, "version")
	harness.WantCode(t, r, 0)
	if !strings.HasPrefix(r.Stdout, "timmy dev") {
		t.Fatalf("stdout = %q", r.Stdout)
	}
	r = harness.Run(t, dir, nil, "--help")
	harness.WantCode(t, r, 0)
	for _, c := range []string{"scan", "grounded", "ungrounded", "draft", "checks"} {
		if !strings.Contains(r.Stdout, c) {
			t.Errorf("help missing %q", c)
		}
	}
}

func TestBinaryKillSwitchRoundTrip(t *testing.T) {
	dir := t.TempDir()
	harness.WantCode(t, harness.Run(t, dir, nil, "grounded", "--reason", "game day cancelled"), 0)
	if _, err := os.Stat(filepath.Join(dir, ".timmy", "GROUNDED")); err != nil {
		t.Fatalf("lock file missing: %v", err)
	}

	r := harness.Run(t, dir, nil, "scan")
	harness.WantCode(t, r, 3)
	if !strings.Contains(r.Stderr, "Timmy is grounded: game day cancelled (by user:integration)") {
		t.Fatalf("stderr = %q", r.Stderr)
	}

	harness.WantCode(t, harness.Run(t, dir, nil, "ungrounded"), 0)
	r = harness.Run(t, dir, nil, "scan")
	harness.WantCode(t, r, 2) // the real scan runs, and nothing is configured to scan
	if !strings.Contains(r.Stderr, "no scouts are enabled") {
		t.Fatalf("stderr = %q", r.Stderr)
	}
}

func TestBinaryManualLockFileGrounds(t *testing.T) {
	// Operators can ground Timmy with nothing but `touch`.
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, ".timmy"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, ".timmy", "GROUNDED"), nil, 0o600)
	harness.WantCode(t, harness.Run(t, dir, nil, "report"), 3)
}

func TestBinaryRejectsUnsupportedLevels(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "timmy.yaml"), []byte("level: 3\n"), 0o600)
	r := harness.Run(t, dir, nil, "scan")
	harness.WantCode(t, r, 1)
	if !strings.Contains(r.Stderr, "level: 3 (unleashed) is not available in v0.1") {
		t.Fatalf("stderr = %q", r.Stderr)
	}
}

func TestBinaryUsageErrors(t *testing.T) {
	dir := t.TempDir()
	harness.WantCode(t, harness.Run(t, dir, nil, "detonate"), 2)
	harness.WantCode(t, harness.Run(t, dir, nil, "scan", "--bogus"), 2)
}
