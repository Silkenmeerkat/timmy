package contracts

import (
	"fmt"
	"unicode/utf8"
)

// MaxHeadlineRunes caps Story headlines so they fit report cards and Slack.
const MaxHeadlineRunes = 120

// Story is LLM output: one Finding or a chain of them told as an attack path.
// It is always validated, and its citations checked against the FactIndex,
// before rendering.
type Story struct {
	FindingIDs   []string `json:"finding_ids"`
	Rank         int      `json:"rank"`
	Headline     string   `json:"headline"`
	Narrative    string   `json:"narrative"`
	Voice        string   `json:"voice"` // Timmy's line(s); empty at attitude 0
	CitedFactIDs []string `json:"cited_fact_ids"`
}

// Validate checks the Story's structural invariants. Whether citations exist
// is checked by the brain's validate package, which has the FactIndex.
func (s Story) Validate() error {
	const typ = "story"
	if len(s.FindingIDs) == 0 {
		return invalid(typ, "finding_ids", "requires at least one finding id")
	}
	if firstBlank(s.FindingIDs) >= 0 {
		return invalid(typ, "finding_ids", "entry %d is empty", firstBlank(s.FindingIDs))
	}
	if s.Rank < 1 {
		return invalid(typ, "rank", "must be at least 1, got %d", s.Rank)
	}
	if blank(s.Headline) {
		return invalid(typ, "headline", "must not be empty")
	}
	if utf8.RuneCountInString(s.Headline) > MaxHeadlineRunes {
		return invalid(typ, "headline", "has %d characters, max %d", utf8.RuneCountInString(s.Headline), MaxHeadlineRunes)
	}
	if blank(s.Narrative) {
		return invalid(typ, "narrative", "must not be empty")
	}
	if len(s.CitedFactIDs) == 0 {
		return invalid(typ, "cited_fact_ids", "requires at least one fact id")
	}
	if firstBlank(s.CitedFactIDs) >= 0 {
		return invalid(typ, "cited_fact_ids", "entry %d is empty", firstBlank(s.CitedFactIDs))
	}
	return nil
}

// StoryBatch is the decoded output of a ranking/chaining LLM call.
type StoryBatch struct {
	Stories []Story `json:"stories"`
}

// Validate validates every story and names the failing index.
func (b StoryBatch) Validate() error {
	for i, s := range b.Stories {
		if err := s.Validate(); err != nil {
			ve := err.(*ValidationError) //nolint:errorlint // Story.Validate only returns unwrapped *ValidationError
			ve.Msg = fmt.Sprintf("stories[%d]: %s", i, ve.Msg)
			return ve
		}
	}
	return nil
}
