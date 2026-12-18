package skills

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
)

type run struct {
	out, errOut string
	err         error
}

func execSkills(t *testing.T, cfg config.Config, stateDir string, env cmdEnv, args ...string) run {
	t.Helper()
	var out, errb bytes.Buffer
	d := &cli.Deps{Config: cfg, StateDir: stateDir, Stdout: &out, Stderr: &errb}
	cmd := newSkillsCmd(d, env)
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	err := cmd.ExecuteContext(context.Background())
	return run{out.String(), errb.String(), err}
}

func emptyEnv() cmdEnv { return cmdEnv{Embedded: fstest.MapFS{}} }

func noPaths() config.Config { return config.Config{} }

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if e.IsDir() {
			return os.MkdirAll(dst, 0o750)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLintCommandPassesCleanSkills(t *testing.T) {
	r := execSkills(t, noPaths(), t.TempDir(), emptyEnv(), "lint", "--path", filepath.Join(fixtures, "pass"))
	if r.err != nil || !strings.Contains(r.out, "ok: 1 skill") {
		t.Fatalf("err = %v, out = %q", r.err, r.out)
	}
}

func TestLintCommandFailsWithSpecificMessages(t *testing.T) {
	r := execSkills(t, noPaths(), t.TempDir(), emptyEnv(), "lint", "--path", filepath.Join(fixtures, "fail", "link-broken"))
	if r.err == nil || !strings.Contains(r.err.Error(), "1 error") {
		t.Fatalf("err = %v", r.err)
	}
	if !strings.Contains(r.out, "summarizing-incidents/SKILL.md:") || !strings.Contains(r.out, "error [link-broken]") || !strings.Contains(r.out, "MISSING.md") {
		t.Errorf("out = %q", r.out)
	}
}

func TestLintCommandWarningsDoNotFail(t *testing.T) {
	r := execSkills(t, noPaths(), t.TempDir(), emptyEnv(), "lint", "--path", filepath.Join(fixtures, "fail", "name-gerund"))
	if r.err != nil || !strings.Contains(r.out, "warning [name-gerund]") || !strings.Contains(r.out, "0 errors, 1 warning") {
		t.Fatalf("err = %v, out = %q", r.err, r.out)
	}
}

func TestLintCommandUsesConfigPathsAndSkipsMissingOnes(t *testing.T) {
	cfg := config.Config{Skills: config.Skills{Paths: []string{filepath.Join(t.TempDir(), "nope"), filepath.Join(fixtures, "fail", "backslash-path")}}}
	r := execSkills(t, cfg, t.TempDir(), emptyEnv(), "lint")
	if r.err == nil || !strings.Contains(r.out, "[backslash-path]") {
		t.Fatalf("err = %v, out = %q", r.err, r.out)
	}
}

func TestLintCommandLintsEmbeddedSkills(t *testing.T) {
	env := cmdEnv{Embedded: fstest.MapFS{"demo/SKILL.md": skillFile("demo", "bad", "b")}}
	r := execSkills(t, noPaths(), t.TempDir(), env, "lint")
	if r.err == nil || !strings.Contains(r.out, "demo/SKILL.md") {
		t.Fatalf("err = %v, out = %q", r.err, r.out)
	}
}

func TestLintCommandRejectsAMissingExplicitPath(t *testing.T) {
	r := execSkills(t, noPaths(), t.TempDir(), emptyEnv(), "lint", "--path", filepath.Join(t.TempDir(), "gone"))
	if r.err == nil || !strings.Contains(r.err.Error(), "opening skills directory") {
		t.Fatalf("err = %v", r.err)
	}
}

func TestLintCommandRejectsAnUnopenableConfigPath(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Skills: config.Skills{Paths: []string{file}}}
	r := execSkills(t, cfg, t.TempDir(), emptyEnv(), "lint")
	if r.err == nil {
		t.Fatal("a file is not a skills directory")
	}
}

// jobSkillDir copies the passing job fixture into a temp skills directory.
func jobSkillDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	copyTree(t, filepath.Join(fixtures, "pass-job"), dir)
	return dir
}

func writeReplay(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "replay.json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const (
	goodReplay = `{"s1":"Summary: ok","s2":"calm","s3":"Evidence: f1"}`
	badReplay  = `{"s1":"nothing","s2":"blame them","s3":"???"}`
)

func TestEvalAndBaselineCommandsWriteRouterRecordsAndEvalResults(t *testing.T) {
	dir, state := jobSkillDir(t), t.TempDir()
	cfg := config.Config{Skills: config.Skills{Paths: []string{dir}}}

	r := execSkills(t, cfg, state, emptyEnv(), "eval", "ranking-resilience-findings", "--models", "m1,m2", "--replay", writeReplay(t, goodReplay))
	if r.err != nil {
		t.Fatal(r.err)
	}
	if !strings.Contains(r.out, "m1: 3/3 (100%)") || !strings.Contains(r.out, "m2: 3/3 (100%)") {
		t.Errorf("out = %q", r.out)
	}
	raw, err := os.ReadFile(filepath.Join(state, "skill-evals.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	wantLines := []string{
		`{"skill":"ranking-resilience-findings","job":"rank_findings","model":"m1","passed":3,"total":3}`,
		`{"skill":"ranking-resilience-findings","job":"chain_stories","model":"m1","passed":3,"total":3}`,
		`{"skill":"ranking-resilience-findings","job":"rank_findings","model":"m2","passed":3,"total":3}`,
		`{"skill":"ranking-resilience-findings","job":"chain_stories","model":"m2","passed":3,"total":3}`,
	}
	if diff := cmp.Diff(wantLines, strings.Split(strings.TrimSpace(string(raw)), "\n")); diff != "" {
		t.Errorf("results (-want +got):\n%s", diff)
	}

	r = execSkills(t, cfg, state, emptyEnv(), "baseline", "ranking-resilience-findings", "--models", "m1", "--replay", writeReplay(t, badReplay))
	if r.err != nil {
		t.Fatal(r.err)
	}
	if !strings.Contains(r.out, "m1: 0/3 (0%)") || !strings.Contains(r.out, "s1: contains") || !strings.Contains(r.out, "s2: not_contains") {
		t.Errorf("failures must be listed: %q", r.out)
	}
	after, _ := os.ReadFile(filepath.Join(state, "skill-evals.jsonl"))
	if string(after) != string(raw) {
		t.Error("baseline results must never touch the qualification file")
	}
	if b, err := os.ReadFile(filepath.Join(state, "skill-baselines.jsonl")); err != nil || !strings.Contains(string(b), `"model":"m1","passed":0,"total":3`) {
		t.Errorf("baseline file = %q, %v", b, err)
	}
	md, err := os.ReadFile(filepath.Join(dir, "ranking-resilience-findings", "EVAL_RESULTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(md), "| m1 | 3/3 (100%) | 0/3 (0%) |") || !strings.Contains(string(md), "| m2 | 3/3 (100%) | not run |") {
		t.Errorf("EVAL_RESULTS.md:\n%s", md)
	}
}

func TestEvalCommandCustomResultsPaths(t *testing.T) {
	dir, state := jobSkillDir(t), t.TempDir()
	cfg := config.Config{Skills: config.Skills{Paths: []string{dir}}}
	res, base := filepath.Join(state, "q.jsonl"), filepath.Join(state, "b.jsonl")
	r := execSkills(t, cfg, state, emptyEnv(), "eval", "ranking-resilience-findings", "--models", "m", "--replay", writeReplay(t, goodReplay), "--results", res, "--baseline-results", base)
	if r.err != nil {
		t.Fatal(r.err)
	}
	if _, err := os.Stat(res); err != nil {
		t.Errorf("--results ignored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "skill-evals.jsonl")); err == nil {
		t.Error("default results file must not be written when --results is given")
	}
	r = execSkills(t, cfg, state, emptyEnv(), "baseline", "ranking-resilience-findings", "--models", "m", "--replay", writeReplay(t, goodReplay), "--results", res, "--baseline-results", base)
	if _, err := os.Stat(base); r.err != nil || err != nil {
		t.Errorf("--baseline-results ignored: %v %v", r.err, err)
	}
}

func TestEvalCommandForSkillWithoutAJobRecordsNothing(t *testing.T) {
	dir, state := t.TempDir(), t.TempDir()
	copyTree(t, filepath.Join(fixtures, "pass"), dir)
	cfg := config.Config{Skills: config.Skills{Paths: []string{dir}}}
	r := execSkills(t, cfg, state, emptyEnv(), "eval", "summarizing-incidents", "--models", "m", "--replay", writeReplay(t, goodReplay))
	if r.err != nil || !strings.Contains(r.out, "m: 3/3") || !strings.Contains(r.out, "serves no job") {
		t.Fatalf("err = %v, out = %q", r.err, r.out)
	}
	if _, err := os.Stat(filepath.Join(state, "skill-evals.jsonl")); err == nil {
		t.Error("no job, so nothing to qualify")
	}
	if _, err := os.Stat(filepath.Join(dir, "summarizing-incidents", "EVAL_RESULTS.md")); err == nil {
		t.Error("EVAL_RESULTS.md is only for skills with a job")
	}
}

func TestEvalCommandEmbeddedSkillSavesRecordsThenExplainsWhyNoMarkdown(t *testing.T) {
	state := t.TempDir()
	env := cmdEnv{Embedded: fstest.MapFS{
		"ranking-resilience-findings/SKILL.md":      skillFile("ranking-resilience-findings", "d. Use when x.", "b\n"),
		"ranking-resilience-findings/evals/a.jsonl": &fstest.MapFile{Data: []byte(`{"id":"s1","input":"x","checks":[{"type":"contains","value":"Summary"}]}` + "\n")},
	}}
	r := execSkills(t, noPaths(), state, env, "eval", "ranking-resilience-findings", "--models", "m", "--replay", writeReplay(t, `{"s1":"Summary"}`))
	if r.err == nil || !strings.Contains(r.err.Error(), "built-in") || !strings.Contains(r.err.Error(), "skill-evals.jsonl") {
		t.Fatalf("err = %v", r.err)
	}
	if b, _ := os.ReadFile(filepath.Join(state, "skill-evals.jsonl")); !strings.Contains(string(b), `"passed":1,"total":1`) {
		t.Errorf("records must still be saved: %q", b)
	}
}

func TestEvalCommandErrors(t *testing.T) {
	dir := jobSkillDir(t)
	cfg := config.Config{Skills: config.Skills{Paths: []string{dir}}}
	state := t.TempDir()
	replay := writeReplay(t, goodReplay)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no models", []string{"eval", "ranking-resilience-findings", "--replay", replay}, "--models"},
		{"unknown skill", []string{"eval", "nope", "--models", "m", "--replay", replay}, `skill "nope" not found`},
		{"missing replay file", []string{"eval", "ranking-resilience-findings", "--models", "m", "--replay", filepath.Join(state, "gone.json")}, "gone.json"},
		{"invalid replay file", []string{"eval", "ranking-resilience-findings", "--models", "m", "--replay", writeReplay(t, "[1]")}, "JSON object"},
		{"replay lacks a scenario", []string{"eval", "ranking-resilience-findings", "--models", "m", "--replay", writeReplay(t, `{}`)}, ""},
		{"no provider", []string{"eval", "ranking-resilience-findings", "--models", "m"}, "--replay"},
		{"unwritable results", []string{"eval", "ranking-resilience-findings", "--models", "m", "--replay", replay, "--results", filepath.Join(state, "no", "dir.jsonl")}, "no/dir.jsonl"},
		{"missing skill name", []string{"eval", "--models", "m"}, "accepts 1 arg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := execSkills(t, cfg, state, emptyEnv(), tt.args...)
			if tt.want == "" {
				// A provider error fails scenarios, not the command.
				if r.err != nil || !strings.Contains(r.out, "m: 0/3") {
					t.Fatalf("err = %v, out = %q", r.err, r.out)
				}
				return
			}
			if r.err == nil || !strings.Contains(r.err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", r.err, tt.want)
			}
		})
	}
}

func TestEvalCommandUsesTheWiredProviderFactory(t *testing.T) {
	dir := jobSkillDir(t)
	cfg := config.Config{Skills: config.Skills{Paths: []string{dir}}}
	t.Cleanup(func() { SetProviderFactory(nil) })

	SetProviderFactory(func(config.Config) (Provider, error) {
		return ReplayProvider{"s1": "Summary", "s2": "ok", "s3": "evidence"}, nil
	})
	r := execSkills(t, cfg, t.TempDir(), emptyEnv(), "eval", "ranking-resilience-findings", "--models", "m")
	if r.err != nil || !strings.Contains(r.out, "m: 3/3") {
		t.Fatalf("err = %v, out = %q", r.err, r.out)
	}

	SetProviderFactory(func(config.Config) (Provider, error) { return nil, os.ErrInvalid })
	r = execSkills(t, cfg, t.TempDir(), emptyEnv(), "eval", "ranking-resilience-findings", "--models", "m")
	if r.err == nil || !strings.Contains(r.err.Error(), "invalid argument") {
		t.Fatalf("err = %v", r.err)
	}
}

func TestEvalCommandReportsCorruptRecordFiles(t *testing.T) {
	dir, state := jobSkillDir(t), t.TempDir()
	cfg := config.Config{Skills: config.Skills{Paths: []string{dir}}}
	corrupt := filepath.Join(state, "corrupt.jsonl")
	if err := os.WriteFile(corrupt, []byte("{nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := []string{"eval", "ranking-resilience-findings", "--models", "m", "--replay", writeReplay(t, goodReplay)}
	// The qualification file is corrupt: appending succeeds, reading back fails.
	r := execSkills(t, cfg, state, emptyEnv(), append(base, "--results", corrupt)...)
	if r.err == nil || !strings.Contains(r.err.Error(), "line 1") {
		t.Errorf("corrupt results err = %v", r.err)
	}
	r = execSkills(t, cfg, state, emptyEnv(), append(base, "--baseline-results", corrupt)...)
	if r.err == nil || !strings.Contains(r.err.Error(), "line 1") {
		t.Errorf("corrupt baselines err = %v", r.err)
	}
}

func TestEvalCommandReportsUnopenableSkillDirectories(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Skills: config.Skills{Paths: []string{file}}}
	r := execSkills(t, cfg, t.TempDir(), emptyEnv(), "eval", "x", "--models", "m", "--replay", writeReplay(t, goodReplay))
	if r.err == nil || !strings.Contains(r.err.Error(), "opening skills directory") {
		t.Fatalf("err = %v", r.err)
	}
}
