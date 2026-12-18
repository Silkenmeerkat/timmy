// Package stories builds the deterministic Story output that Timmy produces
// without an LLM, and completes LLM output so no Finding goes unreported.
package stories

import (
	"slices"
	"sort"
	"strings"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Deterministic returns one Story per finding, ranked by severity (highest
// first) and then by finding id so the order is stable. It is the output when
// llm.enabled is false and the fallback whenever the LLM path fails.
func Deterministic(findings []contracts.Finding) contracts.StoryBatch {
	sorted := slices.Clone(findings)
	sort.SliceStable(sorted, func(i, j int) bool {
		if ri, rj := sorted[i].Severity.Rank(), sorted[j].Severity.Rank(); ri != rj {
			return ri > rj
		}
		return sorted[i].ID < sorted[j].ID
	})
	out := make([]contracts.Story, len(sorted))
	for i, f := range sorted {
		out[i] = storyFor(f, i+1)
	}
	return contracts.StoryBatch{Stories: out}
}

func storyFor(f contracts.Finding, rank int) contracts.Story {
	headline := f.Title
	if runes := []rune(headline); len(runes) > contracts.MaxHeadlineRunes {
		headline = strings.TrimSpace(string(runes[:contracts.MaxHeadlineRunes]))
	}
	return contracts.Story{
		FindingIDs:   []string{f.ID},
		Rank:         rank,
		Headline:     headline,
		Narrative:    f.Detail,
		CitedFactIDs: slices.Clone(f.Evidence),
	}
}

// Complete appends a deterministic Story, in severity order, for every
// finding that no story in b mentions, so a model omitting a finding never
// hides it from the report. Ranks are renumbered 1..n.
func Complete(b contracts.StoryBatch, findings []contracts.Finding) contracts.StoryBatch {
	covered := map[string]bool{}
	for _, s := range b.Stories {
		for _, id := range s.FindingIDs {
			covered[id] = true
		}
	}
	var missing []contracts.Finding
	for _, f := range findings {
		if !covered[f.ID] {
			missing = append(missing, f)
		}
	}
	out := slices.Clone(b.Stories)
	out = append(out, Deterministic(missing).Stories...)
	for i := range out {
		out[i].Rank = i + 1
	}
	return contracts.StoryBatch{Stories: out}
}
