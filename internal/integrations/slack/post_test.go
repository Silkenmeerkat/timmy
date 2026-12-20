package slack

import (
	"context"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func sampleSummary() Summary {
	return Summary{
		ScanID: 3, At: scanStart, Grade: "C", Score: 74, Facts: 7, Findings: 3,
		Counts: map[contracts.Severity]int{contracts.SeverityCritical: 1, contracts.SeverityHigh: 2},
		Stories: []contracts.Story{
			{Rank: 1, Headline: "Open <!channel> bucket", Narrative: "Anyone & everyone can read it."},
			{Rank: 2, Headline: "Lonely database", Narrative: "No backups."},
		},
		Drafts: []contracts.ExperimentDraft{{Request: contracts.ExperimentRequest{ID: "exp-1", FindingID: "f1", Action: "aws:ec2:stop-instances", Environment: "staging", Hypothesis: "Traffic <fails> over."}, Filename: "exp-1.json"}},
	}
}

func TestPostSummaryThread(t *testing.T) {
	fs := newFakeSlack(t)
	ts, err := Post(context.Background(), fs.api(), "C123", sampleSummary())
	if err != nil {
		t.Fatal(err)
	}
	calls := fs.all()
	if len(calls) != 4 {
		t.Fatalf("%d API calls, want 4 (summary, 2 stories, 1 draft): %+v", len(calls), calls)
	}
	for _, c := range calls {
		if c.Method != "chat.postMessage" || c.Form.Get("token") != "xoxb-test-token" || c.Form.Get("channel") != "C123" {
			t.Fatalf("unexpected call %+v", c)
		}
	}
	head := calls[0]
	if head.Form.Get("thread_ts") != "" {
		t.Fatalf("summary must not be a reply, got thread_ts %q", head.Form.Get("thread_ts"))
	}
	if ts != "1700000000.1001" {
		t.Fatalf("returned ts = %q, want the summary's", ts)
	}
	text := head.Form.Get("text")
	for _, want := range []string{"Grade C", "74/100", "3 findings", "critical 1, high 2", "scan 3"} {
		if !strings.Contains(text, want) {
			t.Errorf("summary text %q lacks %q", text, want)
		}
	}
	for i, c := range calls[1:] {
		if c.Form.Get("thread_ts") != ts {
			t.Errorf("call %d thread_ts = %q, want %q", i+1, c.Form.Get("thread_ts"), ts)
		}
	}
	story := calls[1].Form.Get("text")
	if !strings.Contains(story, "Open &lt;!channel&gt; bucket") || !strings.Contains(story, "Anyone &amp; everyone") {
		t.Errorf("story text %q is not escaped", story)
	}
	if strings.Contains(story, "<!channel>") {
		t.Errorf("story text %q can mention the channel", story)
	}
}

func TestPostDraftApprovalButton(t *testing.T) {
	fs := newFakeSlack(t)
	if _, err := Post(context.Background(), fs.api(), "C123", sampleSummary()); err != nil {
		t.Fatal(err)
	}
	draft := fs.all()[3]
	if !strings.Contains(draft.Form.Get("text"), "exp-1") {
		t.Errorf("fallback text %q does not name the draft", draft.Form.Get("text"))
	}
	var found bool
	for _, b := range blocksOf(t, draft).BlockSet {
		raw, _ := jsonOf(b)
		if strings.Contains(raw, `"action_id":"`+ApproveActionID+`"`) && strings.Contains(raw, `"value":"exp-1"`) {
			found = true
		}
		if strings.Contains(raw, "<fails>") {
			t.Errorf("block %s holds unescaped text", raw)
		}
	}
	if !found {
		t.Fatalf("no approve button with value exp-1 in %s", draft.Form.Get("blocks"))
	}
}

func TestPostWithoutStoriesOrDrafts(t *testing.T) {
	fs := newFakeSlack(t)
	s := sampleSummary()
	s.Stories, s.Drafts = nil, nil
	if _, err := Post(context.Background(), fs.api(), "C1", s); err != nil {
		t.Fatal(err)
	}
	if n := len(fs.all()); n != 1 {
		t.Fatalf("%d calls, want only the summary", n)
	}
}

func TestPostErrors(t *testing.T) {
	for _, stage := range []int{1, 2, 4} {
		fs := newFakeSlack(t)
		api := &failingAfter{API: fs.api(), ok: stage - 1}
		if _, err := Post(context.Background(), api, "C1", sampleSummary()); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Errorf("stage %d: err = %v, want the post error", stage, err)
		}
	}
	fs := newFakeSlack(t)
	fs.fail = "channel_not_found"
	_, err := Post(context.Background(), fs.api(), "C1", sampleSummary())
	if err == nil || !strings.Contains(err.Error(), "channel_not_found") {
		t.Fatalf("err = %v, want channel_not_found", err)
	}
	if strings.Contains(err.Error(), "xoxb") {
		t.Fatalf("error leaks the token: %v", err)
	}
}

func TestPlural(t *testing.T) {
	if got := plural(1, "finding"); got != "1 finding" {
		t.Fatalf("plural(1) = %q", got)
	}
	if got := plural(0, "finding"); got != "0 findings" {
		t.Fatalf("plural(0) = %q", got)
	}
}
