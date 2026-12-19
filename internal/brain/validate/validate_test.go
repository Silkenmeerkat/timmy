package validate

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var at = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

type world struct {
	findings []contracts.Finding
	facts    *contracts.FactIndex
	// ids by name
	f1, f2         contracts.Finding
	fact1a, fact1b contracts.Fact // evidence of f1's resource (rds)
	fact2          contracts.Fact // resource of f2 (sg)
}

func newWorld(t *testing.T) world {
	t.Helper()
	rds := contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "rds.db_instance", ID: "arn:rds:prod-db"}
	sg := contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "ec2.security_group", ID: "sg-123"}
	mk := func(r contracts.ResourceRef, key string, v any) contracts.Fact {
		f, err := contracts.NewFact(r, key, v, "test", at)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	w := world{
		fact1a: mk(rds, "backup.retention_days", 0),
		fact1b: mk(rds, "publicly_accessible", true),
		fact2:  mk(sg, "ingress.open_to_world", true),
	}
	meta := func(id string) contracts.CheckMeta {
		return contracts.CheckMeta{ID: id, Title: id, Provider: "aws", ResourceKinds: []string{"x"}, DefaultSeverity: contracts.SeverityHigh, Docs: "d"}
	}
	var err error
	w.f1, err = contracts.NewFinding(meta("aws.rds.backup"), rds, contracts.FindingInput{Detail: "d", BlastRadius: "b", Remediation: "r", Evidence: []string{w.fact1a.ID}})
	if err != nil {
		t.Fatal(err)
	}
	w.f2, err = contracts.NewFinding(meta("aws.sg.open"), sg, contracts.FindingInput{Detail: "d", BlastRadius: "b", Remediation: "r", Evidence: []string{w.fact2.ID}})
	if err != nil {
		t.Fatal(err)
	}
	w.findings = []contracts.Finding{w.f1, w.f2}
	w.facts = contracts.NewFactIndex(w.fact1a, w.fact1b, w.fact2)
	return w
}

func story(rank int, findings []string, facts []string) contracts.Story {
	return contracts.Story{FindingIDs: findings, Rank: rank, Headline: "h", Narrative: "n", CitedFactIDs: facts}
}

func newEmitter() (Emitter, *audit.Recorder) {
	rec := &audit.Recorder{}
	return Emitter{Sink: rec, Clock: contracts.FixedClock(at)}, rec
}

func TestStoriesKeepsValidAndRenumbers(t *testing.T) {
	w := newWorld(t)
	em, rec := newEmitter()
	batch := contracts.StoryBatch{Stories: []contracts.Story{
		story(5, []string{w.f2.ID}, []string{w.fact2.ID}),
		story(2, []string{w.f1.ID}, []string{w.fact1a.ID, w.fact1b.ID}),
	}}
	got, err := Stories(batch, w.findings, w.facts, em)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Stories) != 2 || got.Stories[0].FindingIDs[0] != w.f1.ID || got.Stories[0].Rank != 1 || got.Stories[1].Rank != 2 {
		t.Fatalf("stories = %+v, want ordered by original rank and renumbered 1..n", got.Stories)
	}
	if len(rec.Events()) != 0 {
		t.Fatalf("events for a clean batch: %+v", rec.Events())
	}
	if batch.Stories[0].Rank != 5 {
		t.Fatal("input batch was modified")
	}
}

func TestStoriesChainCitesFactsOfAnyCitedFinding(t *testing.T) {
	w := newWorld(t)
	em, _ := newEmitter()
	chain := story(1, []string{w.f1.ID, w.f2.ID}, []string{w.fact1a.ID, w.fact2.ID})
	got, err := Stories(contracts.StoryBatch{Stories: []contracts.Story{chain}}, w.findings, w.facts, em)
	if err != nil || len(got.Stories) != 1 {
		t.Fatalf("chain dropped: %+v %v", got, err)
	}
}

func TestStoriesDropsBadCitations(t *testing.T) {
	w := newWorld(t)
	cases := map[string]struct {
		s      contracts.Story
		reason string
	}{
		"unknown finding":     {story(1, []string{"nope"}, []string{w.fact1a.ID}), "unknown finding id"},
		"unknown fact":        {story(1, []string{w.f1.ID}, []string{"invented"}), "unknown fact id"},
		"fact of other thing": {story(1, []string{w.f1.ID}, []string{w.fact2.ID}), "none of the cited findings"},
		"mixed valid+invalid": {story(1, []string{w.f1.ID}, []string{w.fact1a.ID, "invented"}), "unknown fact id"},
		"structurally broken": {contracts.Story{FindingIDs: []string{w.f1.ID}, Rank: 1, Headline: strings.Repeat("x", 500), Narrative: "n", CitedFactIDs: []string{w.fact1a.ID}}, "invalid story"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			em, rec := newEmitter()
			good := story(2, []string{w.f2.ID}, []string{w.fact2.ID})
			got, err := Stories(contracts.StoryBatch{Stories: []contracts.Story{c.s, good}}, w.findings, w.facts, em)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Stories) != 1 || got.Stories[0].FindingIDs[0] != w.f2.ID || got.Stories[0].Rank != 1 {
				t.Fatalf("stories = %+v", got.Stories)
			}
			events := rec.Events()
			if len(events) != 1 || events[0].Kind != "story.dropped" || events[0].Actor != "timmy" || !events[0].At.Equal(at) {
				t.Fatalf("events = %+v", events)
			}
			p := events[0].Payload
			if r, _ := p["reason"].(string); !strings.Contains(r, c.reason) {
				t.Errorf("reason = %q, want mention of %q", r, c.reason)
			}
			if p["story_index"] != float64(0) {
				t.Errorf("story_index = %v", p["story_index"])
			}
			if diff := cmp.Diff([]any{c.s.FindingIDs[0]}, p["finding_ids"].([]any)[:1]); diff != "" {
				t.Errorf("finding_ids (-want +got):\n%s", diff)
			}
		})
	}
}

func TestStoriesNamesTheOffendingID(t *testing.T) {
	w := newWorld(t)
	em, rec := newEmitter()
	_, _ = Stories(contracts.StoryBatch{Stories: []contracts.Story{story(1, []string{w.f1.ID}, []string{"fact-xyz"})}}, w.findings, w.facts, em)
	if r := rec.Events()[0].Payload["reason"].(string); !strings.Contains(r, "fact-xyz") {
		t.Errorf("reason %q does not name the invented id", r)
	}
	em2, rec2 := newEmitter()
	_, _ = Stories(contracts.StoryBatch{Stories: []contracts.Story{story(1, []string{"find-xyz"}, []string{w.fact1a.ID})}}, w.findings, w.facts, em2)
	if r := rec2.Events()[0].Payload["reason"].(string); !strings.Contains(r, "find-xyz") {
		t.Errorf("reason %q does not name the invented id", r)
	}
}

func TestStoriesEmptyBatch(t *testing.T) {
	w := newWorld(t)
	em, _ := newEmitter()
	got, err := Stories(contracts.StoryBatch{}, w.findings, w.facts, em)
	if err != nil || len(got.Stories) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestStoriesAuditFailureIsAnError(t *testing.T) {
	w := newWorld(t)
	em := Emitter{Sink: failSink{}, Clock: contracts.FixedClock(at)}
	_, err := Stories(contracts.StoryBatch{Stories: []contracts.Story{story(1, []string{"nope"}, []string{"x"})}}, w.findings, w.facts, em)
	if err == nil {
		t.Fatal("a drop that cannot be audited must fail")
	}
	em.Clock = contracts.FixedClock(time.Time{})
	if _, err := Stories(contracts.StoryBatch{Stories: []contracts.Story{story(1, []string{"nope"}, []string{"x"})}}, w.findings, w.facts, em); err == nil {
		t.Fatal("unbuildable audit event accepted")
	}
}

type failSink struct{}

func (failSink) Audit(contracts.AuditEvent) error { return errors.New("down") }

func TestStoriesKeepsInputOrderForEqualRanks(t *testing.T) {
	w := newWorld(t)
	em, _ := newEmitter()
	a := story(1, []string{w.f1.ID}, []string{w.fact1a.ID})
	a.Headline = "a"
	b := story(1, []string{w.f2.ID}, []string{w.fact2.ID})
	b.Headline = "b"
	got, err := Stories(contracts.StoryBatch{Stories: []contracts.Story{a, b}}, w.findings, w.facts, em)
	if err != nil || got.Stories[0].Headline != "a" || got.Stories[1].Headline != "b" {
		t.Fatalf("%+v %v", got.Stories, err)
	}
}

func TestStoriesDropsFactsOfAnotherResourceThatSharesTheID(t *testing.T) {
	deployment := contracts.ResourceRef{Provider: contracts.ProviderK8s, Kind: "apps/v1/Deployment", ID: "shop/api"}
	service := contracts.ResourceRef{Provider: contracts.ProviderK8s, Kind: "v1/Service", ID: "shop/api"}
	mk := func(r contracts.ResourceRef) contracts.Fact {
		f, err := contracts.NewFact(r, "k", true, "test", at)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	depFact, svcFact := mk(deployment), mk(service)
	meta := contracts.CheckMeta{ID: "k8s.x", Title: "t", Provider: "k8s", ResourceKinds: []string{deployment.Kind}, DefaultSeverity: contracts.SeverityLow, Docs: "d"}
	finding, err := contracts.NewFinding(meta, deployment, contracts.FindingInput{Detail: "d", BlastRadius: "b", Remediation: "r", Evidence: []string{depFact.ID}})
	if err != nil {
		t.Fatal(err)
	}
	em, rec := newEmitter()
	got, err := Stories(contracts.StoryBatch{Stories: []contracts.Story{story(1, []string{finding.ID}, []string{svcFact.ID})}},
		[]contracts.Finding{finding}, contracts.NewFactIndex(depFact, svcFact), em)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Stories) != 0 || len(rec.Kinds()) != 1 || rec.Kinds()[0] != "story.dropped" {
		t.Fatalf("a Service fact must not back a Deployment finding: stories %d, audit %v", len(got.Stories), rec.Kinds())
	}
}
