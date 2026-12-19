package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/brain/stories"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/skills"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	skillsfs "github.com/Silkenmeerkat/timmy/skills"

	_ "github.com/Silkenmeerkat/timmy/internal/skills/builtin" // registers the skill validators
)

// realSkills is the loader the binary uses: the embedded skills and their validators.
func realSkills() skills.Loader {
	return skills.NewLoader(skills.Source{Label: "embedded", FS: skillsfs.FS})
}

type brainWorld struct {
	findings []contracts.Finding
	facts    []contracts.Fact
	ix       *contracts.FactIndex
}

func newBrainWorld(t *testing.T) brainWorld {
	t.Helper()
	f1, k1 := findingOn(t, contracts.ProviderAWS, "aws.a", "r1", contracts.SeverityHigh)
	f2, k2 := findingOn(t, contracts.ProviderAWS, "aws.b", "r2", contracts.SeverityLow)
	return brainWorld{findings: []contracts.Finding{f1, f2}, facts: []contracts.Fact{k1, k2}, ix: contracts.NewFactIndex(k1, k2)}
}

// storiesFor is a valid ranking answer: one story per finding, f2 first.
func (w brainWorld) answer(cite func(contracts.Fact) string) map[string]any {
	var out []map[string]any
	for i := range w.findings {
		idx := len(w.findings) - 1 - i // the model puts the last finding first
		f := w.findings[idx]
		out = append(out, map[string]any{
			"finding_ids": []string{f.ID}, "rank": i + 1, "headline": "model: " + f.Title,
			"narrative": "model narrative", "voice": "", "cited_fact_ids": []string{cite(w.facts[idx])},
		})
	}
	return map[string]any{"stories": out}
}

func (w brainWorld) honest() map[string]any {
	return w.answer(func(f contracts.Fact) string { return f.ID })
}

func fixtureFS(t *testing.T, response any) fstest.MapFS {
	t.Helper()
	body, err := json.Marshal(map[string]any{"job": "rank_findings", "prompt_hash": "*", "response": response})
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{"rank.json": {Data: body}}
}

func newBrain(t *testing.T, cfg config.Config, env Env) (*brain, *audit.Recorder) {
	t.Helper()
	rec := &audit.Recorder{}
	if env.Skills == nil {
		env.Skills = realSkills()
	}
	return &brain{cfg: cfg, stateDir: t.TempDir(), clock: contracts.FixedClock(t0), env: env, store: openStore(t), sink: rec}, rec
}

func fakeLLM(models ...string) config.Config {
	cfg := config.Default()
	cfg.LLM.Models = models
	return cfg
}

func fakeEnv(fx fstest.MapFS) Env {
	return Env{Getenv: func(k string) string { return map[string]string{"TIMMY_FAKE_LLM": "1"}[k] }, Fixtures: fx}
}

func headlines(b contracts.StoryBatch) []string {
	var out []string
	for _, s := range b.Stories {
		out = append(out, s.Headline)
	}
	return out
}

func TestBrainIsDeterministicWithoutAnLLM(t *testing.T) {
	w := newBrainWorld(t)
	off := config.Default()
	off.LLM.Enabled = false
	off.LLM.Models = []string{"fake/m"}
	noModels := config.Default()
	for name, cfg := range map[string]config.Config{"llm disabled": off, "no models configured": noModels} {
		t.Run(name, func(t *testing.T) {
			b, rec := newBrain(t, cfg, fakeEnv(fixtureFS(t, w.honest())))
			got, warns, err := b.stories(context.Background(), w.findings, w.ix)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(stories.Deterministic(w.findings), got); diff != "" {
				t.Errorf("stories (-want +got):\n%s", diff)
			}
			if len(rec.Events()) != 0 || len(warns) != 0 {
				t.Errorf("no LLM, yet audit %v warnings %v", rec.Kinds(), warns)
			}
		})
	}
}

func TestBrainRanksWithTheFakeLLMAndLearnsFromIt(t *testing.T) {
	w := newBrainWorld(t)
	b, rec := newBrain(t, fakeLLM("fake/m"), fakeEnv(fixtureFS(t, w.honest())))
	got, warns, err := b.stories(context.Background(), w.findings, w.ix)
	if err != nil || len(warns) != 0 {
		t.Fatalf("err = %v, warnings = %v", err, warns)
	}
	if diff := cmp.Diff([]string{"model: " + w.findings[1].Title, "model: " + w.findings[0].Title}, headlines(got)); diff != "" {
		t.Errorf("headlines (-want +got):\n%s", diff)
	}
	if kinds := rec.Kinds(); len(kinds) != 1 || kinds[0] != "llm.call" {
		t.Errorf("audit = %v, want one llm.call", kinds)
	}
	outcomes, err := b.store.Recent(contracts.JobRankFindings, "fake/m", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Success != 1 || outcomes[0].Model != "fake/m" {
		t.Errorf("the router must learn the model did well: %+v", outcomes)
	}
}

func TestBrainDropsInventedCitationsAuditsThemAndTeachesTheRouter(t *testing.T) {
	w := newBrainWorld(t)
	invent := w.answer(func(f contracts.Fact) string {
		if f.ID == w.facts[0].ID {
			return "invented-fact"
		}
		return f.ID
	})
	b, rec := newBrain(t, fakeLLM("fake/m"), fakeEnv(fixtureFS(t, invent)))
	got, _, err := b.stories(context.Background(), w.findings, w.ix)
	if err != nil {
		t.Fatal(err)
	}
	// The story with the invented citation is gone; its finding is still reported.
	if len(got.Stories) != 2 || got.Stories[0].Headline != "model: "+w.findings[1].Title || got.Stories[1].Headline != w.findings[0].Title {
		t.Errorf("headlines = %v", headlines(got))
	}
	dropped := 0
	for _, k := range rec.Kinds() {
		if k == "story.dropped" {
			dropped++
		}
	}
	if dropped != 1 {
		t.Errorf("story.dropped events = %d (%v)", dropped, rec.Kinds())
	}
	outcomes, _ := b.store.Recent(contracts.JobRankFindings, "fake/m", 10)
	if len(outcomes) != 1 || outcomes[0].Success != 0.5 {
		t.Errorf("half the stories survived: outcomes = %+v", outcomes)
	}
}

func TestBrainFallsBackWhenTheModelHasNoAnswer(t *testing.T) {
	w := newBrainWorld(t)
	b, rec := newBrain(t, fakeLLM("fake/m"), fakeEnv(fstest.MapFS{"other.json": {Data: []byte(`{"job":"remediation","prompt_hash":"*","response":{}}`)}}))
	got, _, err := b.stories(context.Background(), w.findings, w.ix)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(stories.Deterministic(w.findings), got); diff != "" {
		t.Errorf("stories (-want +got):\n%s", diff)
	}
	if !contains(rec.Kinds(), "llm.fallback") {
		t.Errorf("audit = %v, want llm.fallback", rec.Kinds())
	}
	outcomes, _ := b.store.Recent(contracts.JobRankFindings, "fake/m", 10)
	if len(outcomes) != 1 || outcomes[0].Success != 0 {
		t.Errorf("a model without an answer scores 0: %+v", outcomes)
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func TestBrainFallsBackWithAWarningWhenTheProviderCannotBeBuilt(t *testing.T) {
	w := newBrainWorld(t)
	// The fake LLM was requested but no fixtures were given.
	b, rec := newBrain(t, fakeLLM("fake/m"), Env{Getenv: func(k string) string { return map[string]string{"TIMMY_FAKE_LLM": "1"}[k] }})
	got, warns, err := b.stories(context.Background(), w.findings, w.ix)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(stories.Deterministic(w.findings), got); diff != "" {
		t.Errorf("stories (-want +got):\n%s", diff)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "LLM unavailable") || !strings.Contains(warns[0], "fixtures") {
		t.Errorf("warnings = %v", warns)
	}
	if kinds := rec.Kinds(); len(kinds) != 1 || kinds[0] != "llm.unavailable" {
		t.Errorf("audit = %v", kinds)
	}
}

// chatServer answers every request like an OpenAI-compatible model that returns content.
func chatServer(t *testing.T, content any, calls *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		*calls++
		_, _ = io.Copy(io.Discard, r.Body)
		c, _ := json.Marshal(content)
		quoted, _ := json.Marshal(string(c))
		rw.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(rw, `{"id":"c","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":%s}}],"usage":{"prompt_tokens":1000,"completion_tokens":500,"total_tokens":1500}}`, quoted)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestBrainOnlyUsesModelsThatPassedTheSkillEvals(t *testing.T) {
	w := newBrainWorld(t)
	srv := chatServer(t, w.honest(), new(int))
	cfg := config.Default()
	cfg.LLM.Models = []string{"local/qwen"}
	cfg.LLM.Endpoints = map[string]string{"local": srv.URL + "/v1"}
	cfg.LLM.Pricing = map[string]config.Price{"local/qwen": {InputPerMTok: 1000, OutputPerMTok: 2000}}
	b, rec := newBrain(t, cfg, Env{Getenv: func(string) string { return "" }})

	// Without eval results nobody is qualified: deterministic output, no model call.
	got, _, err := b.stories(context.Background(), w.findings, w.ix)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(stories.Deterministic(w.findings), got); diff != "" {
		t.Errorf("unqualified model was used (-want +got):\n%s", diff)
	}
	if contains(rec.Kinds(), "llm.call") || !contains(rec.Kinds(), "llm.fallback") {
		t.Errorf("audit = %v", rec.Kinds())
	}

	// The record `timmy skills eval` writes qualifies it.
	line := `{"skill":"ranking-resilience-findings","job":"rank_findings","model":"local/qwen","passed":5,"total":5}` + "\n"
	if err := os.WriteFile(filepath.Join(b.stateDir, skills.EvalsFile), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _, err = b.stories(context.Background(), w.findings, w.ix)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Stories) != 2 || !strings.HasPrefix(got.Stories[0].Headline, "model: ") {
		t.Errorf("headlines = %v", headlines(got))
	}
	outcomes, _ := b.store.Recent(contracts.JobRankFindings, "local/qwen", 10)
	if len(outcomes) != 1 || outcomes[0].Success != 1 || outcomes[0].CostUSD != 2 { // 1000 in at $1000/M + 500 out at $2000/M
		t.Errorf("outcome = %+v, want success 1 and the spend of the call", outcomes)
	}
}

func TestBrainReportsUnreadableEvalResults(t *testing.T) {
	w := newBrainWorld(t)
	cfg := config.Default()
	cfg.LLM.Models = []string{"local/qwen"}
	cfg.LLM.Endpoints = map[string]string{"local": "http://127.0.0.1:1/v1"}
	b, rec := newBrain(t, cfg, Env{Getenv: func(string) string { return "" }})
	if err := os.WriteFile(filepath.Join(b.stateDir, skills.EvalsFile), []byte("not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, warns, err := b.stories(context.Background(), w.findings, w.ix)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(stories.Deterministic(w.findings), got); diff != "" {
		t.Errorf("stories (-want +got):\n%s", diff)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "LLM unavailable") || !contains(rec.Kinds(), "llm.unavailable") {
		t.Errorf("warnings = %v, audit = %v", warns, rec.Kinds())
	}
}

func TestBrainCachesModelAnswersInMemory(t *testing.T) {
	w := newBrainWorld(t)
	calls := 0
	srv := chatServer(t, w.honest(), &calls)
	cfg := config.Default()
	cfg.LLM.Models = []string{"local/qwen"}
	cfg.LLM.Endpoints = map[string]string{"local": srv.URL + "/v1"}
	b, _ := newBrain(t, cfg, Env{Getenv: func(string) string { return "" }})
	line := `{"skill":"s","job":"rank_findings","model":"local/qwen","passed":5,"total":5}` + "\n"
	_ = os.WriteFile(filepath.Join(b.stateDir, skills.EvalsFile), []byte(line), 0o600)
	for range 2 {
		if _, _, err := b.stories(context.Background(), w.findings, w.ix); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Errorf("model calls = %d, want 1: the second scan of the same findings is a cache hit", calls)
	}
}

func TestStoreCacheTreatsAFailingStoreAsAMiss(t *testing.T) {
	s := openStore(t)
	c := storeCache{ctx: context.Background(), store: s}
	c.Put("k", json.RawMessage(`{"a":1}`))
	if v, ok := c.Get("k"); !ok || string(v) != `{"a":1}` {
		t.Fatalf("round trip = %s %v", v, ok)
	}
	if _, ok := c.Get("other"); ok {
		t.Fatal("unknown key hit")
	}
	_ = s.Close()
	if _, ok := c.Get("k"); ok {
		t.Fatal("a failing store must read as a miss")
	}
	c.Put("k", json.RawMessage(`{}`)) // must not panic
}

func TestOpenSkillsServesTheEmbeddedSkillsAndConfiguredDirectories(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Skills.Paths = []string{filepath.Join(dir, "missing"), dir}
	l, closeSkills, err := openSkills(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSkills()
	if s, err := l.ForJob(contracts.JobRankFindings); err != nil || s.Meta.Name != "ranking-resilience-findings" {
		t.Fatalf("ForJob = %+v, %v", s, err)
	}
	file := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Skills.Paths = []string{file}
	if _, _, err := openSkills(cfg); err == nil {
		t.Fatal("a skills path that is not a directory must be an error")
	}
}

// backwards is a clock that runs backwards, which makes a call's latency negative.
type backwards struct{ now time.Time }

func (c *backwards) Now() time.Time { c.now = c.now.Add(-time.Second); return c.now }

func TestBrainWarnsWhenAnOutcomeCannotBeRecorded(t *testing.T) {
	w := newBrainWorld(t)
	b, _ := newBrain(t, fakeLLM("fake/m"), fakeEnv(fixtureFS(t, w.honest())))
	b.clock = &backwards{now: t0}
	got, warns, err := b.stories(context.Background(), w.findings, w.ix)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Stories) != 2 {
		t.Errorf("the stories must survive a recording failure: %v", headlines(got))
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "could not record how fake/m did") {
		t.Errorf("warnings = %v", warns)
	}
}

type failingSink struct{}

func (failingSink) Audit(contracts.AuditEvent) error { return errors.New("audit disk full") }

func TestBrainFailsWhenItCannotAuditThatTheLLMIsUnavailable(t *testing.T) {
	w := newBrainWorld(t)
	b, _ := newBrain(t, fakeLLM("fake/m"), Env{Getenv: func(k string) string { return map[string]string{"TIMMY_FAKE_LLM": "1"}[k] }})
	b.sink = failingSink{}
	if _, _, err := b.stories(context.Background(), w.findings, w.ix); err == nil || !strings.Contains(err.Error(), "audit disk full") {
		t.Fatalf("err = %v", err)
	}
}
