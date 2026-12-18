package providers

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestFakeMatchesJobAndPromptHash(t *testing.T) {
	req := Request{Job: contracts.JobRankFindings, System: "s", Messages: []Message{{Role: RoleUser, Content: "u"}}}
	hash := PromptHash(req)
	fsys := fstest.MapFS{
		"exact.json":    {Data: []byte(`{"job":"rank_findings","prompt_hash":"` + hash + `","response":{"which":"exact"},"usage":{"input_tokens":10,"output_tokens":4}}`)},
		"default.json":  {Data: []byte(`{"job":"rank_findings","prompt_hash":"*","response":{"which":"default"}}`)},
		"other.json":    {Data: []byte(`{"job":"remediation","prompt_hash":"*","response":{"which":"remediation"}}`)},
		"notes.txt":     {Data: []byte(`ignored, not json`)},
		"sub/deep.json": {Data: []byte(`{"job":"persona_voice","prompt_hash":"*","response":{"which":"deep"}}`)},
	}
	f, err := NewFake(fsys)
	if err != nil {
		t.Fatal(err)
	}

	got, err := f.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.JSON) != `{"which":"exact"}` || got.Usage.InputTokens != 10 || got.Usage.OutputTokens != 4 {
		t.Fatalf("exact match: %s %+v", got.JSON, got.Usage)
	}

	req.System = "different prompt"
	got, err = f.Complete(context.Background(), req)
	if err != nil || string(got.JSON) != `{"which":"default"}` {
		t.Fatalf("wildcard fallback: %s %v", got.JSON, err)
	}

	got, err = f.Complete(context.Background(), Request{Job: contracts.JobRemediation})
	if err != nil || string(got.JSON) != `{"which":"remediation"}` {
		t.Fatalf("job separation: %s %v", got.JSON, err)
	}
	got, err = f.Complete(context.Background(), Request{Job: contracts.JobPersonaVoice})
	if err != nil || string(got.JSON) != `{"which":"deep"}` {
		t.Fatalf("nested fixture: %s %v", got.JSON, err)
	}
}

func TestFakeWithoutFixtureReturnsErrNoFixture(t *testing.T) {
	f, err := NewFake(fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Complete(context.Background(), Request{Job: contracts.JobDraftExperiment})
	if !errors.Is(err, ErrNoFixture) {
		t.Fatalf("err = %v, want ErrNoFixture", err)
	}
}

func TestFakeRejectsBadFixtures(t *testing.T) {
	cases := map[string]string{
		"not json":     `{`,
		"unknown job":  `{"job":"nope","prompt_hash":"*","response":{}}`,
		"no hash":      `{"job":"rank_findings","response":{}}`,
		"no response":  `{"job":"rank_findings","prompt_hash":"*"}`,
		"unknown keys": `{"job":"rank_findings","prompt_hash":"*","response":{},"extra":1}`,
	}
	for name, data := range cases {
		if _, err := NewFake(fstest.MapFS{"bad.json": {Data: []byte(data)}}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestFakeDuplicateFixtureRejected(t *testing.T) {
	one := `{"job":"rank_findings","prompt_hash":"*","response":{}}`
	_, err := NewFake(fstest.MapFS{"a.json": {Data: []byte(one)}, "b.json": {Data: []byte(one)}})
	if err == nil {
		t.Fatal("two fixtures for one job and hash accepted")
	}
}

func TestFakeSupportsNoTools(t *testing.T) {
	f, _ := NewFake(fstest.MapFS{})
	if f.SupportsTools("anything") {
		t.Fatal("fake must behave like a model without tool support")
	}
}

type toolStub struct{ stubProvider }

func (toolStub) SupportsTools(string) bool { return true }

func TestMeteredForwardsToolSupport(t *testing.T) {
	if !NewMetered(&toolStub{}, nil, NewBudget(1)).SupportsTools("m") {
		t.Error("tool-capable inner provider not detected")
	}
	if NewMetered(&stubProvider{}, nil, NewBudget(1)).SupportsTools("m") {
		t.Error("provider without ToolCapable reported as tool-capable")
	}
}

func TestFakeMatchesOnInputHashIndependentOfSystemPrompt(t *testing.T) {
	req := Request{Job: contracts.JobRankFindings, System: "v1 of the skill", Messages: []Message{{Role: RoleUser, Content: "the data"}}}
	key := "input:" + InputHash(req)
	fsys := fstest.MapFS{
		"scenario.json": {Data: []byte(`{"job":"rank_findings","prompt_hash":"` + key + `","response":{"which":"scenario"}}`)},
		"default.json":  {Data: []byte(`{"job":"rank_findings","prompt_hash":"*","response":{"which":"default"}}`)},
	}
	f, err := NewFake(fsys)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := f.Complete(context.Background(), req)
	if string(got.JSON) != `{"which":"scenario"}` {
		t.Fatalf("got %s", got.JSON)
	}
	req.System = "v2 of the skill, reworded"
	got, _ = f.Complete(context.Background(), req)
	if string(got.JSON) != `{"which":"scenario"}` {
		t.Fatalf("system prompt change broke the fixture: %s", got.JSON)
	}
	req.Messages[0].Content = "other data"
	got, _ = f.Complete(context.Background(), req)
	if string(got.JSON) != `{"which":"default"}` {
		t.Fatalf("other input should fall to the default: %s", got.JSON)
	}
}

func TestInputHashIgnoresSystemAndDependsOnMessages(t *testing.T) {
	a := Request{System: "x", Messages: []Message{{Role: RoleUser, Content: "m"}}}
	b := Request{System: "y", Messages: []Message{{Role: RoleUser, Content: "m"}}}
	c := Request{System: "x", Messages: []Message{{Role: RoleUser, Content: "n"}}}
	if InputHash(a) != InputHash(b) || InputHash(a) == InputHash(c) || len(InputHash(a)) != 64 {
		t.Fatal("InputHash must cover messages only")
	}
	if InputHash(a) == PromptHash(a) {
		t.Fatal("InputHash and PromptHash must differ")
	}
}
