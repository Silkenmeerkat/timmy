package draft

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

type env struct {
	t        *testing.T
	dir      string
	out      *bytes.Buffer
	rec      *audit.Recorder
	deps     *cli.Deps
	finding  contracts.Finding
	findings string
	facts    string
}

func newEnv(t *testing.T, level contracts.Level) *env {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Level = level
	cfg.Environments = map[string]config.Environment{"staging": {}}
	cfg.Outputs.OutDir = filepath.Join(dir, "report")
	f, facts := fixture(t, rdsResource(), "rds.failover")
	e := &env{t: t, dir: dir, out: &bytes.Buffer{}, rec: &audit.Recorder{}, finding: f}
	e.deps = &cli.Deps{Config: cfg, Clock: contracts.FixedClock(fixedAt), Audit: e.rec, Actor: "user:sam", Stdout: e.out, Stderr: &bytes.Buffer{}}
	e.findings = e.writeJSON("findings.json", []contracts.Finding{f})
	e.facts = e.writeJSON("facts.json", facts.All())
	return e
}

func (e *env) writeJSON(name string, v any) string {
	e.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		e.t.Fatal(err)
	}
	p := filepath.Join(e.dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) run(args ...string) error {
	e.t.Helper()
	cmd := Command(e.deps)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs(args)
	return cmd.Execute()
}

func (e *env) outDir() string { return filepath.Join(e.deps.Config.Outputs.OutDir, "experiments") }

func TestCommandIsRegisteredAsDraft(t *testing.T) {
	cmd := Command(&cli.Deps{})
	if cmd.Name() != "draft" || cmd.Flags().Lookup("findings") == nil || cmd.Flags().Lookup("facts") == nil || cmd.Flags().Lookup("engine") == nil {
		t.Fatalf("command = %s flags missing", cmd.Name())
	}
}

func TestDraftWritesRenderedFileAndRequest(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	if err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts); err != nil {
		t.Fatal(err)
	}
	name := e.finding.ID + "-rds-failover.fis.json"
	rendered, err := os.ReadFile(filepath.Join(e.outDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	var tpl map[string]any
	if err := json.Unmarshal(rendered, &tpl); err != nil {
		t.Fatalf("rendered file is not JSON: %v", err)
	}
	if tpl["roleArn"] == nil {
		t.Errorf("not a FIS template: %s", rendered)
	}
	reqBytes, err := os.ReadFile(filepath.Join(e.outDir(), e.finding.ID+"-rds-failover.request.json"))
	if err != nil {
		t.Fatal(err)
	}
	var req contracts.ExperimentRequest
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		t.Fatal(err)
	}
	if req.FindingID != e.finding.ID || req.Action != "rds.failover" || req.Validate() != nil {
		t.Errorf("request = %+v", req)
	}
	for _, want := range []string{name, "Draft only", "nothing was executed"} {
		if !strings.Contains(e.out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, e.out.String())
		}
	}
}

func TestDraftIsAudited(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	if err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"policy.decision", "experiment.drafted"}, e.rec.Kinds()); diff != "" {
		t.Fatalf("audit kinds (-want +got):\n%s", diff)
	}
	ev := e.rec.Events()[1]
	want := map[string]any{
		"finding_id": e.finding.ID, "action": "rds.failover", "engine": "aws_fis",
		"file": e.finding.ID + "-rds-failover.fis.json",
	}
	got := map[string]any{}
	for k := range want {
		got[k] = ev.Payload[k]
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("payload (-want +got):\n%s", diff)
	}
	if ev.Kind != "experiment.drafted" || ev.Actor != "user:sam" || !ev.At.Equal(fixedAt) || ev.Payload["request_id"] == "" {
		t.Errorf("event = %+v", ev)
	}
}

func TestDraftRefusesAtLevelZero(t *testing.T) {
	e := newEnv(t, contracts.LevelTattletale)
	err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts)
	if err == nil || !strings.Contains(err.Error(), "drafting experiments needs level 1 (dare); this config is level 0 (tattletale)") {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(e.deps.Config.Outputs.OutDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Error("level 0 must not write anything")
	}
	if len(e.rec.Events()) != 0 {
		t.Error("level 0 must not audit anything")
	}
}

func TestDraftEngineOverride(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	f, facts := fixture(t, deployResource(), "k8s.pod_kill")
	e.findings = e.writeJSON("k8s-findings.json", []contracts.Finding{f})
	e.facts = e.writeJSON("k8s-facts.json", facts.All())
	if err := e.run(f.ID, "--findings", e.findings, "--facts", e.facts, "--engine", "litmus"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(e.outDir(), f.ID+"-k8s-pod_kill.litmus.yaml"))
	if err != nil || !strings.Contains(string(b), "kind: ChaosEngine") {
		t.Fatalf("litmus draft missing: %v\n%s", err, b)
	}
	req, _ := os.ReadFile(filepath.Join(e.outDir(), f.ID+"-k8s-pod_kill.request.json"))
	if !strings.Contains(string(req), `"engine": "litmus"`) {
		t.Errorf("request does not record the engine override:\n%s", req)
	}
}

func TestDraftRejectsEngineTheActionCannotUse(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts, "--engine", "litmus")
	if err == nil || !strings.Contains(err.Error(), "Action 'rds.failover' runs on engine aws_fis, not litmus.") {
		t.Fatalf("err = %v", err)
	}
}

func TestDraftErrors(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	bad := filepath.Join(e.dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := e.writeJSON("other.json", []contracts.Finding{})
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"missing findings flag", []string{e.finding.ID, "--facts", e.facts}, `required flag(s) "findings" not set`},
		{"missing facts flag", []string{e.finding.ID, "--findings", e.findings}, `required flag(s) "facts" not set`},
		{"no finding id", []string{"--findings", e.findings, "--facts", e.facts}, "accepts 1 arg(s), received 0"},
		{"findings file missing", []string{e.finding.ID, "--findings", filepath.Join(e.dir, "nope.json"), "--facts", e.facts}, "reading"},
		{"findings file invalid", []string{e.finding.ID, "--findings", bad, "--facts", e.facts}, "parsing " + bad},
		{"facts file missing", []string{e.finding.ID, "--findings", e.findings, "--facts", filepath.Join(e.dir, "nope.json")}, "reading"},
		{"facts file invalid", []string{e.finding.ID, "--findings", e.findings, "--facts", bad}, "parsing " + bad},
		{"unknown finding", []string{"deadbeef", "--findings", e.findings, "--facts", e.facts}, "finding 'deadbeef' not found in " + e.findings + " (have: " + e.finding.ID + ")"},
		{"empty findings", []string{"deadbeef", "--findings", other, "--facts", e.facts}, "finding 'deadbeef' not found in " + other + " (have: none)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := e.run(tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestDraftPropagatesDraftingFailures(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	f := e.finding
	f.ExperimentHint = ""
	e.findings = e.writeJSON("nohint.json", []contracts.Finding{f})
	if err := e.run(f.ID, "--findings", e.findings, "--facts", e.facts); err == nil || !strings.Contains(err.Error(), "no experiment_hint") {
		t.Fatalf("err = %v", err)
	}
}

func TestDraftPropagatesRenderFailures(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	e.deps.Config.Policy.MaxDurationS = 30 // below AWS FIS's minimum
	err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts)
	if err == nil || !strings.Contains(err.Error(), "at least 60 for AWS FIS") {
		t.Fatalf("err = %v", err)
	}
}

func TestDraftWriteFailures(t *testing.T) {
	name := func(e *env) string { return e.finding.ID + "-rds-failover" }
	tests := []struct {
		name    string
		breakIt func(e *env)
		want    string
	}{
		{"out dir is a file", func(e *env) {
			must(t, os.WriteFile(e.deps.Config.Outputs.OutDir, nil, 0o600))
		}, "creating"},
		{"draft file is a directory", func(e *env) {
			must(t, os.MkdirAll(filepath.Join(e.outDir(), name(e)+".fis.json"), 0o750))
		}, "writing"},
		{"request file is a directory", func(e *env) {
			must(t, os.MkdirAll(filepath.Join(e.outDir(), name(e)+".request.json"), 0o750))
		}, "writing"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, contracts.LevelDare)
			tc.breakIt(e)
			err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type failingSink struct{}

func (failingSink) Audit(contracts.AuditEvent) error { return errors.New("audit disk full") }

type kindFailingSink struct{ kind string }

func (s kindFailingSink) Audit(e contracts.AuditEvent) error {
	if e.Kind == s.kind {
		return errors.New("audit disk full")
	}
	return nil
}

func TestDraftFailsWhenDraftAuditFails(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	e.deps.Audit = kindFailingSink{"experiment.drafted"}
	err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts)
	if err == nil || !strings.Contains(err.Error(), "audit disk full") {
		t.Fatalf("err = %v", err)
	}
}

func TestDraftFailsWhenAuditFails(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	e.deps.Audit = failingSink{}
	err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts)
	if err == nil || !strings.Contains(err.Error(), "audit disk full") {
		t.Fatalf("err = %v", err)
	}
}

func TestDraftFailsOnUnwritableOutput(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	e.deps.Stdout = errWriter{}
	if err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts); err == nil {
		t.Fatal("expected the stdout write error to surface")
	}
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func assertNothingWritten(t *testing.T, e *env) {
	t.Helper()
	if _, err := os.Stat(e.outDir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no draft may be written without an ALLOW, stat err = %v", err)
	}
	if slicesContain(e.rec.Kinds(), "experiment.drafted") {
		t.Error("a refused draft must not be audited as drafted")
	}
}

func slicesContain(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func TestDraftIsRefusedWhenRefereeDenies(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	r := rdsResource()
	r.Tags = map[string]string{"timmy": "never"}
	f, facts := fixture(t, r, "rds.failover")
	e.findings = e.writeJSON("denied-findings.json", []contracts.Finding{f})
	e.facts = e.writeJSON("denied-facts.json", facts.All())
	err := e.run(f.ID, "--findings", e.findings, "--facts", e.facts)
	if err == nil || !strings.Contains(err.Error(), "the Referee denied this draft") || !strings.Contains(err.Error(), "FAIL deny_tags") {
		t.Fatalf("err = %v", err)
	}
	assertNothingWritten(t, e)
	ev := e.rec.Events()[0]
	if ev.Kind != "policy.decision" || ev.Payload["allowed"] != false {
		t.Errorf("decision event = %+v", ev)
	}
}

func TestDraftIsRefusedWhenGrounded(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	e.deps.StateDir = filepath.Join(e.dir, "state")
	if err := (killswitch.Switch{Dir: e.deps.StateDir}).Engage("test", "me", fixedAt); err != nil {
		t.Fatal(err)
	}
	err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts)
	if err == nil || !strings.Contains(err.Error(), "the Referee denied this draft") {
		t.Fatalf("err = %v", err)
	}
	assertNothingWritten(t, e)
}

func TestDraftIsRefusedWhenRefereeFails(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	e.deps.Audit = kindFailingSink{"policy.decision"}
	err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts)
	if err == nil || !strings.Contains(err.Error(), "audit disk full") {
		t.Fatalf("err = %v", err)
	}
	assertNothingWritten(t, e)
}

func TestDraftLeavesNoFilesWhenItsAuditFails(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	e.deps.Audit = kindFailingSink{"experiment.drafted"}
	if err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts); err == nil {
		t.Fatal("expected the audit failure to surface")
	}
	entries, _ := os.ReadDir(e.outDir())
	if len(entries) != 0 {
		t.Errorf("an unaudited draft was left on disk: %v", entries)
	}
}

func TestDraftLeavesNoFilesWhenTheSecondFileFails(t *testing.T) {
	e := newEnv(t, contracts.LevelDare)
	name := e.finding.ID + "-rds-failover"
	must(t, os.MkdirAll(filepath.Join(e.outDir(), name+".request.json"), 0o750))
	if err := e.run(e.finding.ID, "--findings", e.findings, "--facts", e.facts); err == nil {
		t.Fatal("expected the write failure to surface")
	}
	if _, err := os.Stat(filepath.Join(e.outDir(), name+".fis.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the first file must be removed when the second cannot be written, stat err = %v", err)
	}
	if slicesContain(e.rec.Kinds(), "experiment.drafted") {
		t.Error("a draft that was not written must not be audited as drafted")
	}
}
