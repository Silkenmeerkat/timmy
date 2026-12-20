package slack

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/internal/render/formats"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// MaxStories is how many top stories are posted as thread replies.
const MaxStories = 5

// ScanSource is the part of the memory store a summary is read from.
type ScanSource interface {
	LatestScan(ctx context.Context) (memory.Scan, error)
}

// Summary is what Slack shows of the latest scan.
type Summary struct {
	ScanID   int64
	At       time.Time
	Grade    string
	Score    int
	Facts    int
	Findings int
	// Counts is the number of open findings per severity (dismissed ones are left out).
	Counts map[contracts.Severity]int
	// Stories are the top MaxStories stories, best rank first.
	Stories []contracts.Story
	Drafts  []contracts.ExperimentDraft
}

// LoadSummary reads the latest scan from memory. With no scan it returns a
// usage error that says to run `timmy scan`.
func LoadSummary(ctx context.Context, src ScanSource) (Summary, error) {
	s, err := loadSummary(ctx, src)
	if errors.Is(err, memory.ErrNoScans) {
		return Summary{}, cli.UsageError(errors.New("there is no scan to post yet: run `timmy scan` first"))
	}
	return s, err
}

// loadSummary is LoadSummary with memory.ErrNoScans returned as is.
func loadSummary(ctx context.Context, src ScanSource) (Summary, error) {
	sc, err := src.LatestScan(ctx)
	if err != nil {
		return Summary{}, err
	}
	s := Summary{ScanID: sc.ID, At: sc.StartedAt, Facts: len(sc.Facts), Counts: map[contracts.Severity]int{}, Drafts: sc.Drafts}
	var findings []contracts.Finding
	for _, tf := range sc.Findings {
		if tf.Status != memory.StatusDismissed {
			findings = append(findings, tf.Finding)
			s.Counts[tf.Finding.Severity]++
		}
	}
	s.Findings = len(findings)
	s.Grade, s.Score = formats.Grade(findings)
	stories := slices.Clone(sc.Stories)
	slices.SortStableFunc(stories, func(a, b contracts.Story) int { return a.Rank - b.Rank })
	s.Stories = stories[:min(len(stories), MaxStories)]
	return s, nil
}

// severityLine formats "critical 1, high 2" most severe first, or "none".
func severityLine(counts map[contracts.Severity]int) string {
	var parts []string
	for _, sev := range []contracts.Severity{contracts.SeverityCritical, contracts.SeverityHigh, contracts.SeverityMedium, contracts.SeverityLow} {
		if n := counts[sev]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", sev, n))
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

// escape makes text safe for Slack mrkdwn: Slack's three control characters
// are replaced, which also defuses <!channel>, <@U123> and <http://…|label>.
func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// clip shortens s to at most n runes, marking the cut with an ellipsis.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// clean makes untrusted Slack input safe to store: control and format
// characters are dropped, whitespace is collapsed and the result is at most n
// runes.
func clean(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
		default:
			b.WriteRune(r)
		}
	}
	return clip(strings.Join(strings.Fields(b.String()), " "), n)
}
