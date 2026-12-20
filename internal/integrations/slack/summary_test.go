package slack

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

type fakeScans struct {
	scan memory.Scan
	err  error
}

func (f fakeScans) LatestScan(context.Context) (memory.Scan, error) { return f.scan, f.err }

func tracked(id string, sev contracts.Severity, st memory.Status) memory.TrackedFinding {
	return memory.TrackedFinding{Status: st, Finding: contracts.Finding{ID: id, Severity: sev}}
}

var scanStart = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

func TestLoadSummary(t *testing.T) {
	scan := memory.Scan{
		ID: 3, StartedAt: scanStart,
		Facts: make([]contracts.Fact, 7),
		Findings: []memory.TrackedFinding{
			tracked("f1", contracts.SeverityHigh, memory.StatusOpen),
			tracked("f2", contracts.SeverityHigh, memory.StatusOpen),
			tracked("f3", contracts.SeverityCritical, memory.StatusOpen),
			tracked("f4", contracts.SeverityLow, memory.StatusDismissed),
		},
		Stories: []contracts.Story{{Rank: 3, Headline: "c"}, {Rank: 1, Headline: "a"}, {Rank: 2, Headline: "b"}, {Rank: 4, Headline: "d"}, {Rank: 5, Headline: "e"}, {Rank: 6, Headline: "f"}},
		Drafts:  []contracts.ExperimentDraft{{Filename: "x.json"}},
	}
	got, err := LoadSummary(context.Background(), fakeScans{scan: scan})
	if err != nil {
		t.Fatal(err)
	}
	want := Summary{
		ScanID: 3, At: scanStart, Facts: 7, Findings: 3,
		Counts:  map[contracts.Severity]int{contracts.SeverityCritical: 1, contracts.SeverityHigh: 2},
		Stories: []contracts.Story{{Rank: 1, Headline: "a"}, {Rank: 2, Headline: "b"}, {Rank: 3, Headline: "c"}, {Rank: 4, Headline: "d"}, {Rank: 5, Headline: "e"}},
		Drafts:  scan.Drafts,
	}
	want.Grade, want.Score = got.Grade, got.Score
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("summary mismatch (-want +got):\n%s", diff)
	}
	if got.Grade == "" || got.Score <= 0 || got.Score >= 100 {
		t.Fatalf("grade = %q (%d), want a real grade below 100", got.Grade, got.Score)
	}
}

func TestLoadSummaryErrors(t *testing.T) {
	_, err := LoadSummary(context.Background(), fakeScans{err: memory.ErrNoScans})
	if cli.ExitCodeOf(err) != cli.ExitUsage || !strings.Contains(err.Error(), "timmy scan") {
		t.Fatalf("no scan: err = %v (code %d), want a usage error pointing at `timmy scan`", err, cli.ExitCodeOf(err))
	}
	boom := errors.New("boom")
	if _, err := LoadSummary(context.Background(), fakeScans{err: boom}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
}

func TestSeverityLine(t *testing.T) {
	cases := []struct {
		counts map[contracts.Severity]int
		want   string
	}{
		{nil, "none"},
		{map[contracts.Severity]int{contracts.SeverityLow: 1, contracts.SeverityCritical: 2, contracts.SeverityMedium: 3}, "critical 2, medium 3, low 1"},
		{map[contracts.Severity]int{contracts.SeverityHigh: 4}, "high 4"},
	}
	for _, c := range cases {
		if got := severityLine(c.counts); got != c.want {
			t.Errorf("severityLine(%v) = %q, want %q", c.counts, got, c.want)
		}
	}
}

func TestEscape(t *testing.T) {
	got := escape("<!channel> & <@U1> ok")
	if want := "&lt;!channel&gt; &amp; &lt;@U1&gt; ok"; got != want {
		t.Fatalf("escape = %q, want %q", got, want)
	}
}

func TestClip(t *testing.T) {
	if got := clip("héllo wörld", 5); got != "héllo…" {
		t.Fatalf("clip = %q", got)
	}
	if got := clip("short", 5); got != "short" {
		t.Fatalf("clip = %q", got)
	}
}

func TestClean(t *testing.T) {
	if got := clean("a\x00b\nc\u202ed  e", 100); got != "ab c d e" {
		t.Fatalf("clean = %q, want control characters dropped and whitespace collapsed", got)
	}
	if got := clean("abcdefghij", 4); got != "abcd…" {
		t.Fatalf("clean = %q, want clipped", got)
	}
}
