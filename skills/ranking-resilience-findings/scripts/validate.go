// Package validate is the output validator of the ranking-resilience-findings
// skill. Timmy runs it in-process on every decoded StoryBatch; the model
// never runs it. Messages are specific so the model can repair its output
// from them (docs/PLAN.md §4.2).
package validate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	// maxHeadlineRunes mirrors the contract limit so headlines fit report cards.
	maxHeadlineRunes = contracts.MaxHeadlineRunes
	// firstRank is the rank of the most important story.
	firstRank = 1
	// dataTagFragment is what an echoed prompt data block contains; stories
	// must never repeat untrusted data wrappers.
	dataTagFragment = "<data"
	// dataCloseFragment is the closing counterpart.
	dataCloseFragment = "</data"
)

type story struct {
	FindingIDs   []string `json:"finding_ids"`
	Rank         int      `json:"rank"`
	Headline     string   `json:"headline"`
	Narrative    string   `json:"narrative"`
	Voice        string   `json:"voice"`
	CitedFactIDs []string `json:"cited_fact_ids"`
}

type batch struct {
	Stories []story `json:"stories"`
}

// Validate checks a StoryBatch (as a value, pointer or generic map) and
// returns one message per problem; an empty result means it passed.
func Validate(output any) []string {
	raw, err := json.Marshal(output)
	if err != nil {
		return []string{fmt.Sprintf("output is not a StoryBatch: %v", err)}
	}
	var b batch
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return []string{fmt.Sprintf("output is not a StoryBatch (want {\"stories\": [...]}): %v", err)}
	}
	if len(b.Stories) == 0 {
		return []string{"stories is empty: return one story per finding, or one story per chain of related findings"}
	}
	var msgs []string
	owner := map[string]int{} // finding id -> story number that first used it
	for i, s := range b.Stories {
		n := i + 1
		msgs = append(msgs, checkStory(s, n, len(b.Stories), owner)...)
	}
	return msgs
}

func checkStory(s story, n, total int, owner map[string]int) []string {
	var msgs []string
	add := func(format string, args ...any) { msgs = append(msgs, fmt.Sprintf(format, args...)) }

	if want := firstRank + n - 1; s.Rank != want {
		add("story %d has rank %d; ranks must run %d..%d in order (expected %d)", n, s.Rank, firstRank, total, want)
	}
	if strings.TrimSpace(s.Headline) == "" {
		add("story %d headline is empty", n)
	}
	if got := utf8.RuneCountInString(s.Headline); got > maxHeadlineRunes {
		add("story %d headline has %d characters, max %d; shorten it", n, got, maxHeadlineRunes)
	}
	if strings.TrimSpace(s.Narrative) == "" {
		add("story %d narrative is empty", n)
	}
	if s.Voice != "" {
		add("story %d sets voice; Timmy adds persona voice later, leave voice as an empty string", n)
	}
	for _, f := range []struct{ name, text string }{{"headline", s.Headline}, {"narrative", s.Narrative}} {
		lower := strings.ToLower(f.text)
		if strings.Contains(lower, dataTagFragment) || strings.Contains(lower, dataCloseFragment) {
			add("story %d %s contains a <data> tag; never copy data blocks into output", n, f.name)
		}
	}
	if len(s.FindingIDs) == 0 {
		add("story %d cites no finding id; cite the findings it is about", n)
	}
	if len(s.CitedFactIDs) == 0 {
		add("story %d cites no fact id; cite the facts that prove it", n)
	}
	seen := map[string]bool{}
	for _, id := range s.FindingIDs {
		if strings.TrimSpace(id) == "" {
			add("story %d has an empty finding id", n)
			continue
		}
		if seen[id] {
			add("finding %q is listed twice in story %d", id, n)
			continue
		}
		seen[id] = true
		if first, used := owner[id]; used {
			add("finding %q appears in stories %d and %d; put each finding in exactly one story (merge chains into one)", id, first, n)
			continue
		}
		owner[id] = n
	}
	for _, id := range s.CitedFactIDs {
		if strings.TrimSpace(id) == "" {
			add("story %d has an empty fact id", n)
		}
	}
	return msgs
}
