package stories

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var at = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func finding(t *testing.T, check, res string, sev contracts.Severity, title string) (contracts.Finding, contracts.Fact) {
	t.Helper()
	r := contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "x.y", ID: res}
	fact, err := contracts.NewFact(r, "k", 1, "test", at)
	if err != nil {
		t.Fatal(err)
	}
	meta := contracts.CheckMeta{ID: check, Title: title, Provider: "aws", ResourceKinds: []string{"x.y"}, DefaultSeverity: sev, Docs: "d"}
	f, err := contracts.NewFinding(meta, r, contracts.FindingInput{Detail: "detail of " + check, BlastRadius: "blast", Remediation: "fix it", Evidence: []string{fact.ID}})
	if err != nil {
		t.Fatal(err)
	}
	return f, fact
}

func TestDeterministicOneStoryPerFindingRankedBySeverity(t *testing.T) {
	low, _ := finding(t, "c.low", "r1", contracts.SeverityLow, "Low one")
	crit, critFact := finding(t, "c.crit", "r2", contracts.SeverityCritical, "Critical one")
	high2, _ := finding(t, "c.high2", "r4", contracts.SeverityHigh, "High two")
	high1, _ := finding(t, "c.high1", "r3", contracts.SeverityHigh, "High one")

	input := []contracts.Finding{low, crit, high2, high1}
	got := Deterministic(input)
	if len(got.Stories) != 4 {
		t.Fatalf("stories = %d", len(got.Stories))
	}
	var order []string
	for i, s := range got.Stories {
		order = append(order, s.Headline)
		if s.Rank != i+1 {
			t.Errorf("story %d rank = %d", i, s.Rank)
		}
		if err := s.Validate(); err != nil {
			t.Errorf("story %d invalid: %v", i, err)
		}
		if s.Voice != "" {
			t.Errorf("voice must stay empty without an LLM: %q", s.Voice)
		}
	}
	// Severity first, then finding id for a stable order among equals.
	first, second := high1, high2
	if high2.ID < high1.ID {
		first, second = high2, high1
	}
	if diff := cmp.Diff([]string{"Critical one", first.Title, second.Title, "Low one"}, order); diff != "" {
		t.Errorf("order (-want +got):\n%s", diff)
	}
	s := got.Stories[0]
	if diff := cmp.Diff([]string{crit.ID}, s.FindingIDs); diff != "" {
		t.Errorf("finding ids: %s", diff)
	}
	if diff := cmp.Diff([]string{critFact.ID}, s.CitedFactIDs); diff != "" {
		t.Errorf("cited facts: %s", diff)
	}
	if !strings.Contains(s.Narrative, crit.Detail) {
		t.Errorf("narrative = %q, want the finding detail", s.Narrative)
	}

	// Input order does not matter.
	rev := []contracts.Finding{high1, high2, crit, low}
	if diff := cmp.Diff(got, Deterministic(rev)); diff != "" {
		t.Errorf("not deterministic (-first +second):\n%s", diff)
	}
	if input[0].ID != low.ID {
		t.Error("input slice was reordered")
	}
}

func TestDeterministicTruncatesLongTitles(t *testing.T) {
	f, _ := finding(t, "c.long", "r", contracts.SeverityLow, strings.Repeat("é", 300))
	s := Deterministic([]contracts.Finding{f}).Stories[0]
	if n := len([]rune(s.Headline)); n != contracts.MaxHeadlineRunes {
		t.Fatalf("headline has %d runes, want %d", n, contracts.MaxHeadlineRunes)
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestDeterministicEmpty(t *testing.T) {
	if got := Deterministic(nil); len(got.Stories) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestMissingStoriesCoverUnmentionedFindings(t *testing.T) {
	a, _ := finding(t, "c.a", "r1", contracts.SeverityLow, "A")
	b, _ := finding(t, "c.b", "r2", contracts.SeverityHigh, "B")
	c, _ := finding(t, "c.c", "r3", contracts.SeverityCritical, "C")
	existing := contracts.StoryBatch{Stories: []contracts.Story{
		{FindingIDs: []string{a.ID}, Rank: 1, Headline: "llm story", Narrative: "n", CitedFactIDs: []string{"f"}},
	}}
	got := Complete(existing, []contracts.Finding{a, b, c})
	var heads []string
	for _, s := range got.Stories {
		heads = append(heads, s.Headline)
	}
	if diff := cmp.Diff([]string{"llm story", "C", "B"}, heads); diff != "" {
		t.Fatalf("headlines (-want +got):\n%s", diff)
	}
	for i, s := range got.Stories {
		if s.Rank != i+1 {
			t.Errorf("story %d rank %d", i, s.Rank)
		}
	}
	// A chain story covers every finding it cites.
	chain := contracts.StoryBatch{Stories: []contracts.Story{{FindingIDs: []string{b.ID, c.ID}, Rank: 1, Headline: "chain", Narrative: "n", CitedFactIDs: []string{"f"}}}}
	if got := Complete(chain, []contracts.Finding{b, c}); len(got.Stories) != 1 {
		t.Fatalf("covered findings got extra stories: %+v", got.Stories)
	}
}

func TestDeterministicKeepsHeadlineOfExactlyMaxLength(t *testing.T) {
	title := strings.Repeat("x", contracts.MaxHeadlineRunes-1) + " "
	f, _ := finding(t, "c.exact", "r", contracts.SeverityLow, title)
	if got := Deterministic([]contracts.Finding{f}).Stories[0].Headline; got != title {
		t.Fatalf("headline %q was altered although it fits", got)
	}
}
