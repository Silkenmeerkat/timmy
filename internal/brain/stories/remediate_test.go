package stories

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/brain/providers"
	"github.com/Silkenmeerkat/timmy/internal/brain/validate"
	"github.com/Silkenmeerkat/timmy/internal/skills"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

type loader struct{ validator func(any) []string }

func (loader) List() []skills.SkillMeta { return nil }
func (loader) ForJob(contracts.JobType) (skills.LoadedSkill, error) {
	return skills.LoadedSkill{Meta: skills.SkillMeta{Name: "writing-remediations"}, Body: "BODY"}, nil
}
func (loader) ReadFile(string, string) (string, error) { return "", errors.New("none") }
func (l loader) Validate(_ string, out any) []string {
	if l.validator == nil {
		return nil
	}
	return l.validator(out)
}

type remEnv struct {
	rem *Remediator
	rec *audit.Recorder
	f   contracts.Finding
	ix  *contracts.FactIndex
}

func newRemEnv(t *testing.T, fixture string, l loader) *remEnv {
	t.Helper()
	fsys := fstest.MapFS{}
	if fixture != "" {
		fsys["r.json"] = &fstest.MapFile{Data: []byte(fixture)}
	}
	fake, err := providers.NewFake(fsys)
	if err != nil {
		t.Fatal(err)
	}
	rec := &audit.Recorder{}
	clock := contracts.FixedClock(at)
	f, fact := finding(t, "aws.rds.backup", "arn:rds:db", contracts.SeverityHigh, "No backups")
	return &remEnv{
		rem: &Remediator{
			Runner:  &providers.Runner{Provider: fake, Skills: l, Cache: providers.NewMemoryCache(), Audit: rec, Clock: clock},
			Models:  providers.StaticModel("fake/model"),
			Enabled: true,
			Emitter: validate.Emitter{Sink: rec, Clock: clock},
		},
		rec: rec, f: f, ix: contracts.NewFactIndex(fact),
	}
}

func fixtureFor(id string) string {
	return fmt.Sprintf(`{"job":"remediation","prompt_hash":"*","response":{"finding_id":%q,"format":"terraform","snippet":"resource \"aws_db_instance\" \"x\" {}","explanation":"Set retention."}}`, id)
}

func TestRemediateReturnsValidatedModelOutput(t *testing.T) {
	e := newRemEnv(t, "", loader{})
	e.rem.Runner.Provider = mustFake(t, fixtureFor(e.f.ID))
	got, err := e.rem.Remediate(context.Background(), e.f, e.ix)
	if err != nil {
		t.Fatal(err)
	}
	want := Remediation{FindingID: e.f.ID, Format: "terraform", Snippet: `resource "aws_db_instance" "x" {}`, Explanation: "Set retention."}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("(-want +got):\n%s", diff)
	}
}

func mustFake(t *testing.T, fixture string) providers.Provider {
	t.Helper()
	f, err := providers.NewFake(fstest.MapFS{"r.json": {Data: []byte(fixture)}})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRemediateSendsFindingAndFactsAsData(t *testing.T) {
	e := newRemEnv(t, "", loader{})
	var seen providers.Request
	e.rem.Runner.Provider = recording{inner: mustFake(t, fixtureFor(e.f.ID)), seen: &seen}
	if _, err := e.rem.Remediate(context.Background(), e.f, e.ix); err != nil {
		t.Fatal(err)
	}
	user := seen.Messages[0].Content
	if !strings.Contains(user, `<data label="finding">`) || !strings.Contains(user, `<data label="facts">`) || !strings.Contains(user, e.f.ID) {
		t.Fatalf("user message = %q", user)
	}
	if seen.Job != contracts.JobRemediation || seen.Model != "fake/model" {
		t.Fatalf("job/model = %v %v", seen.Job, seen.Model)
	}
}

type recording struct {
	inner providers.Provider
	seen  *providers.Request
}

func (r recording) Complete(ctx context.Context, req providers.Request) (providers.Response, error) {
	*r.seen = req
	return r.inner.Complete(ctx, req)
}

func TestRemediateFallsBackToTheFindingsOwnRemediation(t *testing.T) {
	boom := errors.New("boom")
	cases := map[string]func(e *remEnv){
		"disabled":         func(e *remEnv) { e.rem.Enabled = false },
		"no model":         func(e *remEnv) { e.rem.Models = providers.StaticModel("") },
		"no fixture":       func(e *remEnv) { e.rem.Runner.Provider = mustFake(t, `{"job":"rank_findings","prompt_hash":"*","response":{}}`) },
		"invalid output":   func(e *remEnv) { e.rem.Runner.Skills = loader{validator: func(any) []string { return []string{"bad"} }} },
		"wrong finding id": func(e *remEnv) { e.rem.Runner.Provider = mustFake(t, fixtureFor("someone-else")) },
		"budget": func(e *remEnv) {
			b := providers.NewBudget(1)
			b.Add(2)
			e.rem.Runner.Provider = providers.NewMetered(mustFake(t, fixtureFor(e.f.ID)), nil, b)
		},
		"provider error": func(e *remEnv) { e.rem.Runner.Provider = errProvider{boom} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			e := newRemEnv(t, "", loader{})
			e.rem.Runner.Provider = mustFake(t, fixtureFor(e.f.ID))
			mutate(e)
			got, err := e.rem.Remediate(context.Background(), e.f, e.ix)
			if err != nil {
				t.Fatal(err)
			}
			want := Remediation{FindingID: e.f.ID, Format: FormatText, Explanation: e.f.Remediation}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Fatalf("(-want +got):\n%s", diff)
			}
			if name == "disabled" {
				return
			}
			kinds := e.rec.Kinds()
			if len(kinds) == 0 || kinds[len(kinds)-1] != "llm.fallback" {
				t.Fatalf("audit kinds = %v, want a final llm.fallback", kinds)
			}
			p := e.rec.Events()[len(kinds)-1].Payload
			if p["job"] != "remediation" || p["reason"] == "" {
				t.Fatalf("payload = %v", p)
			}
		})
	}
}

type errProvider struct{ err error }

func (e errProvider) Complete(context.Context, providers.Request) (providers.Response, error) {
	return providers.Response{}, e.err
}

func TestRemediateFailsClosedWhenFallbackCannotBeAudited(t *testing.T) {
	e := newRemEnv(t, "", loader{})
	e.rem.Models = providers.StaticModel("")
	e.rem.Emitter = validate.Emitter{Sink: failingSink{}, Clock: contracts.FixedClock(at)}
	if _, err := e.rem.Remediate(context.Background(), e.f, e.ix); err == nil {
		t.Fatal("unauditable fallback accepted")
	}
}

type failingSink struct{}

func (failingSink) Audit(contracts.AuditEvent) error { return errors.New("down") }
