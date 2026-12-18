package contracts

import (
	"strings"
	"testing"
)

func story() Story {
	return Story{
		FindingIDs:   []string{"f1"},
		Rank:         1,
		Headline:     "Your orders database has a three-day memory",
		Narrative:    "Retention is 3 days; corruption found on day 4 is permanent.",
		Voice:        "Three days? My goldfish remembers longer.",
		CitedFactIDs: []string{"fact1"},
	}
}

func TestStoryValidate(t *testing.T) {
	if err := story().Validate(); err != nil {
		t.Fatal(err)
	}
	// Exactly MaxHeadlineRunes multi-byte runes is fine: the limit counts runes, not bytes.
	s := story()
	s.Headline = strings.Repeat("é", MaxHeadlineRunes)
	if err := s.Validate(); err != nil {
		t.Fatalf("headline at the rune limit rejected: %v", err)
	}

	cases := map[string]struct {
		mut   func(*Story)
		field string
	}{
		"no findings":     {func(s *Story) { s.FindingIDs = nil }, "finding_ids"},
		"blank finding":   {func(s *Story) { s.FindingIDs = []string{""} }, "finding_ids"},
		"rank zero":       {func(s *Story) { s.Rank = 0 }, "rank"},
		"empty headline":  {func(s *Story) { s.Headline = "" }, "headline"},
		"long headline":   {func(s *Story) { s.Headline = strings.Repeat("a", MaxHeadlineRunes+1) }, "headline"},
		"empty narrative": {func(s *Story) { s.Narrative = "" }, "narrative"},
		"no citations":    {func(s *Story) { s.CitedFactIDs = nil }, "cited_fact_ids"},
		"blank citation":  {func(s *Story) { s.CitedFactIDs = []string{" "} }, "cited_fact_ids"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := story()
			tc.mut(&s)
			wantField(t, s.Validate(), "story", tc.field)
		})
	}
}

func TestStoryVoiceMayBeEmpty(t *testing.T) {
	// Attitude 0 renders with no persona, so voice is optional.
	s := story()
	s.Voice = ""
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestStoryBatchValidate(t *testing.T) {
	if err := (StoryBatch{}).Validate(); err != nil {
		t.Fatalf("empty batch is valid: %v", err)
	}
	bad := story()
	bad.Rank = 0
	err := StoryBatch{Stories: []Story{story(), bad}}.Validate()
	wantField(t, err, "story", "rank")
	if !strings.Contains(err.Error(), "stories[1]") {
		t.Fatalf("error should name the failing index: %v", err)
	}
}
