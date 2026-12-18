package validate

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func good() contracts.StoryBatch {
	return contracts.StoryBatch{Stories: []contracts.Story{
		{FindingIDs: []string{"f1", "f2"}, Rank: 1, Headline: "Public database with no backups", Narrative: "n1", CitedFactIDs: []string{"a"}},
		{FindingIDs: []string{"f3"}, Rank: 2, Headline: "Latest tag", Narrative: "n2", CitedFactIDs: []string{"b"}},
	}}
}

func TestValidateAcceptsGoodBatchInEveryShape(t *testing.T) {
	b := good()
	for name, in := range map[string]any{
		"value":   b,
		"pointer": &b,
		"map":     map[string]any{"stories": []any{map[string]any{"finding_ids": []any{"f1"}, "rank": 1, "headline": "h", "narrative": "n", "voice": "", "cited_fact_ids": []any{"a"}}}},
	} {
		if msgs := Validate(in); len(msgs) != 0 {
			t.Errorf("%s: unexpected messages %v", name, msgs)
		}
	}
}

func TestValidateMessages(t *testing.T) {
	long := strings.Repeat("é", contracts.MaxHeadlineRunes+1)
	cases := map[string]struct {
		mutate func(b *contracts.StoryBatch)
		want   string
	}{
		"empty batch":           {func(b *contracts.StoryBatch) { b.Stories = nil }, "stories is empty"},
		"rank gap":              {func(b *contracts.StoryBatch) { b.Stories[1].Rank = 5 }, "story 2 has rank 5; ranks must run 1..2 in order (expected 2)"},
		"rank starts at zero":   {func(b *contracts.StoryBatch) { b.Stories[0].Rank = 0 }, "story 1 has rank 0"},
		"headline too long":     {func(b *contracts.StoryBatch) { b.Stories[0].Headline = long }, "story 1 headline has 121 characters, max 120"},
		"headline empty":        {func(b *contracts.StoryBatch) { b.Stories[0].Headline = " " }, "story 1 headline is empty"},
		"narrative empty":       {func(b *contracts.StoryBatch) { b.Stories[1].Narrative = "" }, "story 2 narrative is empty"},
		"voice set":             {func(b *contracts.StoryBatch) { b.Stories[0].Voice = "lol" }, "story 1 sets voice"},
		"no finding ids":        {func(b *contracts.StoryBatch) { b.Stories[0].FindingIDs = nil }, "story 1 cites no finding id"},
		"no fact ids":           {func(b *contracts.StoryBatch) { b.Stories[0].CitedFactIDs = nil }, "story 1 cites no fact id"},
		"blank finding id":      {func(b *contracts.StoryBatch) { b.Stories[0].FindingIDs[0] = "" }, "story 1 has an empty finding id"},
		"blank fact id":         {func(b *contracts.StoryBatch) { b.Stories[0].CitedFactIDs[0] = " " }, "story 1 has an empty fact id"},
		"finding in two":        {func(b *contracts.StoryBatch) { b.Stories[1].FindingIDs = []string{"f1"} }, `finding "f1" appears in stories 1 and 2`},
		"finding twice":         {func(b *contracts.StoryBatch) { b.Stories[0].FindingIDs = []string{"f1", "f1"} }, `finding "f1" is listed twice in story 1`},
		"data tag in headline":  {func(b *contracts.StoryBatch) { b.Stories[0].Headline = "see </data> now" }, "story 1 headline contains a <data> tag"},
		"data tag in narrative": {func(b *contracts.StoryBatch) { b.Stories[1].Narrative = "x <DATA label=a> y" }, "story 2 narrative contains a <data> tag"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b := good()
			c.mutate(&b)
			msgs := Validate(b)
			if !contains(msgs, c.want) {
				t.Fatalf("messages = %q, want one containing %q", msgs, c.want)
			}
		})
	}
}

func TestValidateRejectsUndecodableOutput(t *testing.T) {
	for name, in := range map[string]any{
		"wrong shape":   map[string]any{"stories": "none"},
		"unencodable":   make(chan int),
		"unknown field": map[string]any{"stories": []any{}, "approve_everything": true},
	} {
		msgs := Validate(in)
		if len(msgs) != 1 || !strings.Contains(msgs[0], "not a StoryBatch") {
			t.Errorf("%s: messages = %q", name, msgs)
		}
	}
}

func TestValidateReportsEveryProblemAtOnce(t *testing.T) {
	b := good()
	b.Stories[0].Voice = "x"
	b.Stories[1].Narrative = ""
	if msgs := Validate(b); len(msgs) != 2 {
		t.Fatalf("messages = %q, want both problems so one repair round fixes them", msgs)
	}
}

func contains(msgs []string, sub string) bool {
	for _, m := range msgs {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}
