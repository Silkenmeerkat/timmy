package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/brain/router"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// fakeProvider answers from a script keyed by model + "/" + scenario id and
// records every request.
type fakeProvider struct {
	answers map[string]string
	errs    map[string]error
	seen    []Request
}

func (f *fakeProvider) Complete(_ context.Context, r Request) (string, error) {
	f.seen = append(f.seen, r)
	key := r.Model + "/" + r.ScenarioID
	if err := f.errs[key]; err != nil {
		return "", err
	}
	return f.answers[key], nil
}

const rankSkill = "ranking-resilience-findings"

func evalLoader(t *testing.T) *FSLoader {
	t.Helper()
	body := "# Ranking\n\n- [SEVERITY.md](SEVERITY.md) " + AlwaysInlineMarker + "\n"
	scenarios := strings.Join([]string{
		`{"id":"s1","input":"first input","checks":[{"type":"contains","value":"Story"},{"type":"not_contains","value":"blame"}]}`,
		`{"id":"s2","input":{"findings":[1,2]},"checks":[{"type":"json"},{"type":"matches","value":"^\\{"}]}`,
		`{"id":"s3","input":"third","checks":[{"type":"validator"}]}`,
	}, "\n") + "\n"
	fsys := fstest.MapFS{
		rankSkill + "/SKILL.md":          skillFile(rankSkill, "Ranks. Use when ranking.", body),
		rankSkill + "/SEVERITY.md":       &fstest.MapFile{Data: []byte("SEVERITY TEXT")},
		rankSkill + "/evals/basic.jsonl": &fstest.MapFile{Data: []byte(scenarios)},
		rankSkill + "/evals/notes.md":    &fstest.MapFile{Data: []byte("not scenarios")},
	}
	l := NewLoader(Source{Label: "embedded", FS: fsys})
	l.lookup = func(skill string) (Validator, bool) {
		return func(output any) []string {
			if m, ok := output.(map[string]any); ok && m["ok"] == true {
				return nil
			}
			return []string{"missing ok:true"}
		}, true
	}
	return l
}

func TestHarnessRunScoresEveryModel(t *testing.T) {
	p := &fakeProvider{
		answers: map[string]string{
			"big/s1":   "A Story about things",
			"big/s2":   `{"a":1}`,
			"big/s3":   "```json\n{\"ok\": true}\n```",
			"small/s1": "blame the intern",
			"small/s2": "not json",
			"small/s3": `{"ok": false}`,
		},
	}
	h := Harness{Loader: evalLoader(t), Provider: p}
	got, err := h.Run(context.Background(), rankSkill, []string{"big", "small"}, ModeSkill)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Model != "big" || got[1].Model != "small" {
		t.Fatalf("results = %+v", got)
	}
	if got[0].Passed != 3 || got[0].Total != 3 || got[0].PassRate() != 1 {
		t.Errorf("big = %+v", got[0])
	}
	small := got[1]
	if small.Passed != 0 || small.Total != 3 || small.PassRate() != 0 {
		t.Errorf("small = %+v", small)
	}
	wantFailures := map[string]string{
		"s1": `not_contains "blame"`,
		"s2": "not valid JSON",
		"s3": "missing ok:true",
	}
	for _, sr := range small.Scenarios {
		if sr.Passed || !strings.Contains(strings.Join(sr.Failures, "\n"), wantFailures[sr.ID]) {
			t.Errorf("scenario %s = %+v, want failure containing %q", sr.ID, sr, wantFailures[sr.ID])
		}
	}
	// s1 for small also lacks "Story": two failures are reported.
	if n := len(small.Scenarios[0].Failures); n != 2 {
		t.Errorf("s1 failures = %v, want both checks reported", small.Scenarios[0].Failures)
	}
}

func TestHarnessBuildsPromptsFromTheSkill(t *testing.T) {
	p := &fakeProvider{}
	h := Harness{Loader: evalLoader(t), Provider: p}
	if _, err := h.Run(context.Background(), rankSkill, []string{"m"}, ModeSkill); err != nil {
		t.Fatal(err)
	}
	if len(p.seen) != 3 {
		t.Fatalf("requests = %d", len(p.seen))
	}
	r := p.seen[0]
	if r.Skill != rankSkill || r.ScenarioID != "s1" || r.Model != "m" || r.User != "first input" {
		t.Errorf("request = %+v", r)
	}
	if !strings.HasPrefix(r.System, "# Ranking") || !strings.HasSuffix(r.System, "SEVERITY TEXT") || strings.Contains(r.System, AlwaysInlineMarker) {
		t.Errorf("system prompt = %q", r.System)
	}
	if p.seen[1].User != `{"findings":[1,2]}` {
		t.Errorf("non-string input should be sent as compact JSON, got %q", p.seen[1].User)
	}

	p.seen = nil
	if _, err := h.Run(context.Background(), rankSkill, []string{"m"}, ModeBaseline); err != nil {
		t.Fatal(err)
	}
	for _, r := range p.seen {
		if r.System != "" {
			t.Errorf("baseline must send no skill, got system %q", r.System)
		}
	}
}

func TestHarnessRubricScenariosSendQueryAndUseTheValidatorOnRawText(t *testing.T) {
	fsys := fstest.MapFS{
		"demo/SKILL.md": skillFile("demo", "d. Use when x.", "b\n"),
		"demo/evals/r.jsonl": &fstest.MapFile{Data: []byte(
			`{"id":"r1","query":"Write the line.","input":{"k":1},"expected_behavior":["x"]}` + "\n" +
				`{"id":"r2","query":"Write the line.","input":"plain","expected_behavior":["x"]}` + "\n")},
	}
	l := NewLoader(Source{Label: "x", FS: fsys})
	var got []any
	l.lookup = func(string) (Validator, bool) {
		return func(o any) []string {
			got = append(got, o)
			if o == "good text" {
				return nil
			}
			return []string{"bad"}
		}, true
	}
	p := &fakeProvider{answers: map[string]string{"m/r1": "good text", "m/r2": `{"as":"json"}`}}
	res, err := Harness{Loader: l, Provider: p}.Run(context.Background(), "demo", []string{"m"}, ModeSkill)
	if err != nil {
		t.Fatal(err)
	}
	if p.seen[0].User != "Write the line.\n\n"+`{"k":1}` || p.seen[1].User != "Write the line.\n\nplain" {
		t.Errorf("user messages = %q, %q", p.seen[0].User, p.seen[1].User)
	}
	if res[0].Passed != 1 || !res[0].Scenarios[0].Passed || res[0].Scenarios[1].Passed {
		t.Errorf("result = %+v", res[0])
	}
	if got[0] != "good text" {
		t.Errorf("non-JSON output must reach the validator as text, got %#v", got[0])
	}
	if m, ok := got[1].(map[string]any); !ok || m["as"] != "json" {
		t.Errorf("JSON output must reach the validator decoded, got %#v", got[1])
	}
}

func TestHarnessProviderErrorFailsTheScenario(t *testing.T) {
	p := &fakeProvider{
		answers: map[string]string{"m/s1": "Story", "m/s2": "{}", "m/s3": `{"ok":true}`},
		errs:    map[string]error{"m/s2": errors.New("rate limited")},
	}
	got, err := Harness{Loader: evalLoader(t), Provider: p}.Run(context.Background(), rankSkill, []string{"m"}, ModeSkill)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Passed != 2 || got[0].Scenarios[1].Passed || !strings.Contains(got[0].Scenarios[1].Failures[0], "provider error: rate limited") {
		t.Errorf("result = %+v", got[0])
	}
}

func TestHarnessErrors(t *testing.T) {
	l := evalLoader(t)
	h := Harness{Loader: l, Provider: &fakeProvider{}}
	if _, err := h.Run(context.Background(), "nope", []string{"m"}, ModeSkill); err == nil || !strings.Contains(err.Error(), `skill "nope" not found`) {
		t.Errorf("unknown skill err = %v", err)
	}
	if _, err := l.Scenarios("nope"); err == nil || !strings.Contains(err.Error(), `skill "nope" not found`) {
		t.Errorf("Scenarios unknown err = %v", err)
	}
	if _, err := h.Run(context.Background(), rankSkill, nil, ModeSkill); err == nil || !strings.Contains(err.Error(), "at least one model") {
		t.Errorf("no models err = %v", err)
	}

	noEvals := NewLoader(Source{Label: "x", FS: fstest.MapFS{"demo/SKILL.md": skillFile("demo", "d. Use when x.", "b")}})
	if _, err := (Harness{Loader: noEvals, Provider: &fakeProvider{}}).Run(context.Background(), "demo", []string{"m"}, ModeSkill); err == nil || !strings.Contains(err.Error(), "no eval scenarios") {
		t.Errorf("no evals err = %v", err)
	}

	bad := NewLoader(Source{Label: "x", FS: fstest.MapFS{
		"demo/SKILL.md":        skillFile("demo", "d. Use when x.", "b"),
		"demo/evals/bad.jsonl": &fstest.MapFile{Data: []byte("{nope\n")},
	}})
	if _, err := (Harness{Loader: bad, Provider: &fakeProvider{}}).Run(context.Background(), "demo", []string{"m"}, ModeSkill); err == nil || !strings.Contains(err.Error(), "evals/bad.jsonl:1") {
		t.Errorf("bad evals err = %v", err)
	}

	unreadable := NewLoader(Source{Label: "x", FS: flakyFS{MapFS: fstest.MapFS{
		"demo/SKILL.md":               skillFile("demo", "d. Use when x.", "b"),
		"demo/evals/unreadable.jsonl": &fstest.MapFile{Data: []byte("{}")},
	}}})
	if _, err := (Harness{Loader: unreadable, Provider: &fakeProvider{}}).Run(context.Background(), "demo", []string{"m"}, ModeSkill); err == nil || !strings.Contains(err.Error(), "unreadable.jsonl") {
		t.Errorf("unreadable evals err = %v", err)
	}

	missingInline := NewLoader(Source{Label: "x", FS: fstest.MapFS{
		"demo/SKILL.md":      skillFile("demo", "d. Use when x.", "[a](GONE.md) "+AlwaysInlineMarker+"\n"),
		"demo/evals/a.jsonl": &fstest.MapFile{Data: []byte(`{"id":"1","input":"x","checks":[{"type":"json"}]}` + "\n")},
	}})
	if _, err := (Harness{Loader: missingInline, Provider: &fakeProvider{}}).Run(context.Background(), "demo", []string{"m"}, ModeSkill); err == nil || !strings.Contains(err.Error(), "GONE.md") {
		t.Errorf("missing inline err = %v", err)
	}
}

func TestQualRecordsMatchTheRouterFormat(t *testing.T) {
	results := []ModelResult{{Model: "ollama/qwen", Passed: 3, Total: 3}, {Model: "openai/tiny", Passed: 0, Total: 3}}
	recs := QualRecords(rankSkill, results)
	want := []QualRecord{
		{Skill: rankSkill, Job: contracts.JobRankFindings, Model: "ollama/qwen", Passed: 3, Total: 3},
		{Skill: rankSkill, Job: contracts.JobChainStories, Model: "ollama/qwen", Passed: 3, Total: 3},
		{Skill: rankSkill, Job: contracts.JobRankFindings, Model: "openai/tiny", Passed: 0, Total: 3},
		{Skill: rankSkill, Job: contracts.JobChainStories, Model: "openai/tiny", Passed: 0, Total: 3},
	}
	if diff := cmp.Diff(want, recs); diff != "" {
		t.Errorf("records (-want +got):\n%s", diff)
	}
	if got := QualRecords("authoring-timmy-checks", results); len(got) != 0 {
		t.Errorf("contributor skills have no job, so nothing qualifies: %v", got)
	}

	path := filepath.Join(t.TempDir(), "evals.jsonl")
	if err := AppendRecords(path, recs[:2]); err != nil {
		t.Fatal(err)
	}
	if err := AppendRecords(path, recs[2:]); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	first, _, _ := strings.Cut(string(raw), "\n")
	if first != `{"skill":"ranking-resilience-findings","job":"rank_findings","model":"ollama/qwen","passed":3,"total":3}` {
		t.Errorf("first line = %s", first)
	}
	if n := strings.Count(string(raw), "\n"); n != 4 {
		t.Errorf("lines = %d, want 4 (append, not overwrite)", n)
	}

	// The router reads exactly this file.
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	quals, err := router.LoadEvalResults(f)
	if err != nil {
		t.Fatalf("router rejected our JSONL: %v", err)
	}
	if !quals.Eligible(contracts.JobChainStories, "ollama/qwen") || quals.Eligible(contracts.JobChainStories, "openai/tiny") {
		t.Error("router eligibility does not follow the recorded pass rates")
	}
}

func TestAppendRecordsFailsOnUnwritablePath(t *testing.T) {
	if err := AppendRecords(filepath.Join(t.TempDir(), "missing-dir", "x.jsonl"), []QualRecord{{Skill: "s"}}); err == nil {
		t.Fatal("expected error")
	}
}

func TestReadRecordsKeepsTheLatestPerModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.jsonl")
	lines := strings.Join([]string{
		`{"skill":"a","job":"rank_findings","model":"m1","passed":1,"total":3}`,
		`{"skill":"b","job":"persona_voice","model":"m1","passed":3,"total":3}`,
		``,
		`{"skill":"a","job":"chain_stories","model":"m1","passed":2,"total":3}`,
		`{"skill":"a","job":"rank_findings","model":"m2","passed":0,"total":3}`,
	}, "\n")
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRecords(path, "a")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["m1"].Passed != 2 || got["m2"].Passed != 0 {
		t.Errorf("records = %+v", got)
	}
	if got, err := ReadRecords(filepath.Join(t.TempDir(), "none.jsonl"), "a"); err != nil || len(got) != 0 {
		t.Errorf("missing file = %v, %v; want empty", got, err)
	}
	if err := os.WriteFile(path, []byte("{nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRecords(path, "a"); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("bad line err = %v", err)
	}
	if _, err := ReadRecords("bad\x00path", "a"); err == nil {
		t.Error("an unopenable path must error")
	}
	if _, err := ReadRecords(t.TempDir(), "a"); err == nil {
		t.Error("a directory is not a results file")
	}
}

func TestRenderResults(t *testing.T) {
	with := map[string]QualRecord{"big": {Passed: 9, Total: 10}, "small": {Passed: 1, Total: 3}}
	base := map[string]QualRecord{"big": {Passed: 5, Total: 10}}
	got := RenderResults("demo", with, base)
	want := `# Eval results: demo

Generated by ` + "`timmy skills eval`" + ` and ` + "`timmy skills baseline`" + `. Do not edit by hand.

| Model | With skill | Without skill |
|---|---|---|
| big | 9/10 (90%) | 5/10 (50%) |
| small | 1/3 (33%) | not run |
`
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
	onlyBase := RenderResults("demo", nil, base)
	if !strings.Contains(onlyBase, "| big | not run | 5/10 (50%) |") {
		t.Errorf("baseline-only row missing:\n%s", onlyBase)
	}
	if !strings.Contains(RenderResults("demo", nil, nil), "No results yet") {
		t.Error("empty results should say so")
	}
}

func TestWriteResultsNeedsAnOnDiskSkill(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "demo"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo", "SKILL.md"), []byte("---\nname: demo\ndescription: d. Use when x.\n---\nb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := OpenDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	embedded := Source{Label: "embedded", FS: fstest.MapFS{"emb/SKILL.md": skillFile("emb", "d. Use when x.", "b")}}
	l := NewLoader(embedded, src.Source)

	if err := l.WriteResults("demo", "# hi\n"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "demo", "EVAL_RESULTS.md")); string(b) != "# hi\n" {
		t.Errorf("file = %q", b)
	}
	if err := l.WriteResults("emb", "x"); err == nil || !strings.Contains(err.Error(), "built-in") {
		t.Errorf("embedded err = %v", err)
	}
	if err := l.WriteResults("nope", "x"); err == nil || !strings.Contains(err.Error(), `skill "nope" not found`) {
		t.Errorf("unknown err = %v", err)
	}
}

func TestReplayProvider(t *testing.T) {
	p := ReplayProvider{"s1": "answer"}
	if got, err := p.Complete(context.Background(), Request{ScenarioID: "s1"}); err != nil || got != "answer" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := p.Complete(context.Background(), Request{ScenarioID: "zz"}); err == nil || !strings.Contains(err.Error(), `"zz"`) {
		t.Errorf("err = %v", err)
	}
	if _, err := ParseReplay([]byte(`{"s1":"a"}`)); err != nil {
		t.Error(err)
	}
	if _, err := ParseReplay([]byte(`[1]`)); err == nil {
		t.Error("replay must be an object of strings")
	}
}
