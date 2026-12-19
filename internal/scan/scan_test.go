package scan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

var brokenMeta = contracts.CheckMeta{
	ID: "test.db.single_az", Title: "Database is single-AZ", Provider: "test", ResourceKinds: []string{"rds.db_instance"},
	DefaultSeverity: contracts.SeverityHigh, Tags: []string{"availability"}, Docs: "d",
}

// brokenCheck finds every database whose multi_az fact is false.
type brokenCheck struct{ meta contracts.CheckMeta }

func (c brokenCheck) Meta() contracts.CheckMeta { return c.meta }

func (c brokenCheck) Run(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	var out []contracts.Finding
	for _, res := range ix.ByKind("rds.db_instance") {
		fact, ok := ix.Value(res, "multi_az")
		if v, isBool := fact.Bool(); ok && isBool && !v {
			f, err := check.FindingFor(c.meta, res, []string{fact.ID}, "multi_az is false", "outage", "enable multi_az", "rds.failover")
			if err != nil {
				return nil, err
			}
			out = append(out, f)
		}
	}
	return out, nil
}

// clockedCheck reports the time it was bound to as the detail of its findings.
type clockedCheck struct {
	brokenCheck
	clock contracts.Clock
}

func (c clockedCheck) WithClock(clock contracts.Clock) check.Check {
	return clockedCheck{c.brokenCheck, clock}
}

func (c clockedCheck) Run(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	got, err := c.brokenCheck.Run(ix)
	for i := range got {
		got[i].Detail = "checked at " + c.clock.Now().Format(time.RFC3339)
	}
	return got, err
}

type panickyCheck struct{}

func (panickyCheck) Meta() contracts.CheckMeta {
	m := brokenMeta
	m.ID = "test.panics"
	return m
}
func (panickyCheck) Run(*contracts.FactIndex) ([]contracts.Finding, error) { panic("boom") }

// dbFact is the multi_az fact of a database; healthy databases have multi_az true.
func dbFact(t testing.TB, p contracts.Provider, id string, multiAZ bool, env string) contracts.Fact {
	t.Helper()
	r := contracts.ResourceRef{Provider: p, Kind: "rds.db_instance", ID: id, Environment: env, Account: "123456789012"}
	f, err := contracts.NewFact(r, "multi_az", multiAZ, "test", t0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// world is a scan setup with scripted scouts.
type world struct {
	t      testing.TB
	in     Inputs
	scouts map[string]*fakeScout
}

func newWorld(t testing.TB) *world {
	t.Helper()
	cfg := config.Default()
	cfg.LLM.Enabled = false
	cfg.Environments = map[string]config.Environment{"staging": {}, "prod": {Protected: true}}
	cfg.Outputs = config.Outputs{Formats: []string{"md", "json"}, OutDir: filepath.Join(t.TempDir(), "report")}
	cfg.Scouts.AWS.Enabled = true
	cfg.Scouts.Terraform = config.TerraformScout{Enabled: true, StateFiles: []string{"plan.json"}}
	w := &world{t: t, scouts: map[string]*fakeScout{"aws": {name: "aws"}, "terraform": {name: "terraform"}}}
	w.in = Inputs{
		Config: cfg, StateDir: filepath.Join(t.TempDir(), "state"), Clock: contracts.FixedClock(t0), Actor: "user:sam",
		Env: Env{
			Getenv:     func(string) string { return "" },
			Skills:     realSkills(),
			ScoutNames: func() []string { return []string{"aws", "k8s", "terraform"} },
			Checks:     func() []check.Check { return []check.Check{brokenCheck{brokenMeta}} },
			Scouts: func(name string) (scout.Factory, bool) {
				s, ok := w.scouts[name]
				if !ok {
					return nil, false
				}
				return func(config.Config, scout.Env) (scout.Scout, error) { return *s, nil }, true
			},
		},
	}
	return w
}

func (w *world) aws(facts ...contracts.Fact) {
	w.scouts["aws"].facts = facts
	w.scouts["aws"].err = nil
}
func (w *world) terraform(facts ...contracts.Fact) { w.scouts["terraform"].facts = facts }

func (w *world) run(opts Options) (Result, error) {
	w.t.Helper()
	return Run(context.Background(), w.in, opts)
}

func (w *world) mustRun(opts Options) Result {
	w.t.Helper()
	res, err := w.run(opts)
	if err != nil {
		w.t.Fatalf("scan failed: %v", err)
	}
	return res
}

func (w *world) store() *memory.Store {
	w.t.Helper()
	s, err := memory.Open(context.Background(), storageURL(w.in.Config, w.in.StateDir), w.in.Clock)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = s.Close() })
	return s
}

func (w *world) openFindings() []string {
	w.t.Helper()
	open, err := w.store().Findings(context.Background(), memory.StatusOpen)
	if err != nil {
		w.t.Fatal(err)
	}
	var ids []string
	for _, f := range open {
		ids = append(ids, f.Finding.Resource.ID)
	}
	return ids
}

func (w *world) read(name string) string {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.in.Config.Outputs.OutDir, name))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(b)
}

func TestScanRunsScoutsChecksStoriesAndRendersTheReport(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"), dbFact(t, contracts.ProviderAWS, "db-ok", true, "staging"))
	w.terraform(dbFact(t, contracts.ProviderTerraform, "aws_db_instance.t", false, ""))

	res := w.mustRun(Options{})

	if res.Facts != 3 || res.Findings != 2 || res.ScanID != 1 {
		t.Errorf("result = %+v", res)
	}
	if diff := cmp.Diff([]string{"aws", "terraform"}, res.Scouts); diff != "" {
		t.Errorf("scouts (-want +got):\n%s", diff)
	}
	if res.BySeverity[contracts.SeverityHigh] != 2 || res.Grade != "B" || res.Score != 80 {
		t.Errorf("severity/grade = %v %s %d", res.BySeverity, res.Grade, res.Score)
	}
	if len(res.Delta.New) != 2 || len(res.Delta.Recurring) != 0 || len(res.Delta.Fixed) != 0 {
		t.Errorf("first scan: everything is new: %+v", res.Delta)
	}
	want := []string{filepath.Join(w.in.Config.Outputs.OutDir, "report.md"), filepath.Join(w.in.Config.Outputs.OutDir, "report.json")}
	if !cmp.Equal(res.Reports, want) {
		t.Errorf("reports = %v, want %v", res.Reports, want)
	}
	md := w.read("report.md")
	for _, want := range []string{"Database is single-AZ", "db-a", "aws_db_instance.t"} {
		if !strings.Contains(md, want) {
			t.Errorf("report.md lacks %q", want)
		}
	}

	sc, err := w.store().LatestScan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Facts) != 3 || len(sc.Findings) != 2 || len(sc.Stories) != 2 {
		t.Errorf("scan in memory: %d facts %d findings %d stories", len(sc.Facts), len(sc.Findings), len(sc.Stories))
	}
	events, err := w.store().AuditLog().Events(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	if diff := cmp.Diff([]string{"scan.completed"}, kinds); diff != "" {
		t.Errorf("audit kinds (-want +got):\n%s", diff)
	}
	if done := events[0]; done.Actor != "user:sam" || done.Payload["findings"] == nil || done.Payload["scan_id"] != float64(1) {
		t.Errorf("scan.completed = %+v", done)
	}
}

func TestScanRefusesWhenGrounded(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	if err := (killswitch.Switch{Dir: w.in.StateDir}).Engage("freeze", "sam", t0); err != nil {
		t.Fatal(err)
	}
	_, err := w.run(Options{})
	var g *GroundedError
	if !errors.As(err, &g) || !g.State.Grounded || g.State.Reason != "freeze" {
		t.Fatalf("err = %v, want *GroundedError", err)
	}
	if _, statErr := os.Stat(filepath.Join(w.in.StateDir, "timmy.db")); !os.IsNotExist(statErr) {
		t.Error("a grounded scan must not even open the database")
	}
	if _, statErr := os.Stat(w.in.Config.Outputs.OutDir); !os.IsNotExist(statErr) {
		t.Error("a grounded scan must not write a report")
	}
}

func TestScanReportsFindingsSeenAgainAsGrudgesAndFixedOnesAsFixed(t *testing.T) {
	w := newWorld(t)
	broken := dbFact(t, contracts.ProviderAWS, "db-a", false, "staging")
	other := dbFact(t, contracts.ProviderAWS, "db-b", false, "staging")
	w.aws(broken, other)
	w.mustRun(Options{})

	w.aws(broken, dbFact(t, contracts.ProviderAWS, "db-b", true, "staging")) // db-b is fixed
	res := w.mustRun(Options{})

	if len(res.Delta.Recurring) != 1 || len(res.Delta.Fixed) != 1 || len(res.Delta.New) != 0 {
		t.Fatalf("delta = %+v", res.Delta)
	}
	if !strings.Contains(w.read("report.md"), "db-a") {
		t.Error("the recurring finding must be reported")
	}
	if !strings.Contains(w.read("report.json"), `"times_seen": 2`) {
		t.Errorf("the second sighting must show up as a grudge:\n%s", w.read("report.json"))
	}
	if diff := cmp.Diff([]string{"db-a"}, w.openFindings()); diff != "" {
		t.Errorf("open findings (-want +got):\n%s", diff)
	}
}

func TestAPartialScanDoesNotMarkOtherProvidersFindingsFixed(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	w.terraform(dbFact(t, contracts.ProviderTerraform, "aws_db_instance.t", false, ""))
	w.mustRun(Options{})

	w.terraform(dbFact(t, contracts.ProviderTerraform, "aws_db_instance.t", true, ""))
	res := w.mustRun(Options{Only: []string{"terraform"}})

	if len(res.Delta.Fixed) != 1 {
		t.Errorf("the Terraform finding is fixed: %+v", res.Delta)
	}
	if diff := cmp.Diff([]string{"db-a"}, w.openFindings()); diff != "" {
		t.Errorf("the AWS finding must stay open (-want +got):\n%s", diff)
	}
}

func TestAScoutThatFailsDoesNotCountAsHavingScannedItsProvider(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	w.terraform(dbFact(t, contracts.ProviderTerraform, "aws_db_instance.t", false, ""))
	w.mustRun(Options{})

	w.scouts["aws"].facts, w.scouts["aws"].err = nil, errors.New("AccessDenied")
	res := w.mustRun(Options{})

	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "AccessDenied") {
		t.Errorf("warnings = %v", res.Warnings)
	}
	if diff := cmp.Diff([]string{"terraform"}, res.Scouts); diff != "" {
		t.Errorf("scouts that completed (-want +got):\n%s", diff)
	}
	if len(res.Delta.Fixed) != 0 {
		t.Errorf("an AWS finding was marked fixed after a failed AWS scan: %+v", res.Delta)
	}
}

func TestScanFailsWhenNoScoutCompletes(t *testing.T) {
	w := newWorld(t)
	w.scouts["aws"].err = errors.New("no credentials")
	w.scouts["terraform"].err = errors.New("plan unreadable")
	if _, err := w.run(Options{}); err == nil || !strings.Contains(err.Error(), "no scout completed") {
		t.Fatalf("err = %v", err)
	}
}

func TestScanBindsClockAwareChecksToTheScanClock(t *testing.T) {
	w := newWorld(t)
	w.in.Env.Checks = func() []check.Check {
		return []check.Check{clockedCheck{brokenCheck{brokenMeta}, contracts.SystemClock{}}}
	}
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	w.mustRun(Options{})
	if want := "checked at " + t0.Format(time.RFC3339); !strings.Contains(w.read("report.md"), want) {
		t.Errorf("the check did not use the scan clock; report lacks %q:\n%s", want, w.read("report.md"))
	}
}

func TestScanReportsCheckErrorsAndKeepsThemForTheReportCommand(t *testing.T) {
	w := newWorld(t)
	w.in.Env.Checks = func() []check.Check { return []check.Check{brokenCheck{brokenMeta}, panickyCheck{}} }
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	res := w.mustRun(Options{})
	if len(res.CheckErrors) != 1 || !strings.Contains(res.CheckErrors[0], "test.panics") {
		t.Fatalf("check errors = %v", res.CheckErrors)
	}
	if !strings.Contains(w.read("report.md"), "test.panics") {
		t.Error("the report must show the check error")
	}
	again, err := Rerender(context.Background(), w.in, ReportOptions{})
	if err != nil || !strings.Contains(w.read("report.md"), "test.panics") || len(again.CheckErrors) != 1 {
		t.Errorf("rerender dropped the check error: %v %v", again.CheckErrors, err)
	}
}

func TestScanAndReportRenderTheSameFiles(t *testing.T) {
	w := newWorld(t)
	w.in.Config.Outputs.Formats = []string{"md", "html", "json", "sarif"}
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	w.terraform(dbFact(t, contracts.ProviderTerraform, "aws_db_instance.t", false, ""))
	scanned := w.mustRun(Options{DefaultEnv: "staging"})
	want := map[string]string{}
	for _, p := range scanned.Reports {
		b, _ := os.ReadFile(p)
		want[filepath.Base(p)] = string(b)
	}

	w.in.Config.Outputs.OutDir = filepath.Join(t.TempDir(), "again")
	res, err := Rerender(context.Background(), w.in, ReportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Reports) != 4 {
		t.Fatalf("reports = %v", res.Reports)
	}
	for _, p := range res.Reports {
		b, _ := os.ReadFile(p)
		if diff := cmp.Diff(want[filepath.Base(p)], string(b)); diff != "" {
			t.Errorf("%s differs between scan and report (-scan +report):\n%s", filepath.Base(p), diff)
		}
	}
}

func TestScanOptionsAreValidatedBeforeAnyWork(t *testing.T) {
	w := newWorld(t)
	bad := 7
	for name, tc := range map[string]struct {
		opts Options
		want string
	}{
		"attitude":      {Options{Attitude: &bad}, "attitude must be 0-3"},
		"format":        {Options{Formats: []string{"pdf"}}, `unknown format "pdf"`},
		"fail-on":       {Options{FailOn: "severe"}, `unknown severity "severe"`},
		"unknown scout": {Options{Only: []string{"gcp"}}, `unknown scout "gcp"`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := w.run(tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) || cli.ExitCodeOf(err) != cli.ExitUsage {
				t.Fatalf("err = %v (exit %d), want usage error containing %q", err, cli.ExitCodeOf(err), tc.want)
			}
		})
	}
	if _, statErr := os.Stat(w.in.StateDir); !os.IsNotExist(statErr) {
		t.Error("a rejected scan created state")
	}
}

func TestScanNeedsRegisteredChecks(t *testing.T) {
	w := newWorld(t)
	w.in.Env.Checks = func() []check.Check { return nil }
	if _, err := w.run(Options{}); err == nil || !strings.Contains(err.Error(), "no checks are registered") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Rerender(context.Background(), w.in, ReportOptions{}); err == nil || !strings.Contains(err.Error(), "no checks are registered") {
		t.Fatalf("report err = %v", err)
	}
}

func TestAttitudeAndFormatOverridesChangeTheReport(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	three := 3
	res := w.mustRun(Options{Attitude: &three, Formats: []string{"json"}})
	if len(res.Reports) != 1 || !strings.HasSuffix(res.Reports[0], "report.json") {
		t.Fatalf("reports = %v", res.Reports)
	}
	if !strings.Contains(w.read("report.json"), `"attitude": 3`) {
		t.Error("--attitude must override the config")
	}
}

func TestLevelOneDraftsExperimentsAndReportsThem(t *testing.T) {
	w := newWorld(t)
	w.in.Config.Level = contracts.LevelDare
	w.in.Config.Policy.BusinessHoursOnly = false
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"), dbFact(t, contracts.ProviderAWS, "db-p", false, "prod"))
	w.terraform(dbFact(t, contracts.ProviderTerraform, "aws_db_instance.t", false, ""))

	res := w.mustRun(Options{DefaultEnv: "staging"})

	if res.DraftsWritten != 2 || res.DraftsRefused != 1 || res.DraftsSkipped != 0 {
		t.Fatalf("drafts = %d written %d refused %d skipped", res.DraftsWritten, res.DraftsRefused, res.DraftsSkipped)
	}
	files, _ := os.ReadDir(filepath.Join(w.in.Config.Outputs.OutDir, "experiments"))
	if len(files) != 4 {
		t.Errorf("experiment files = %d, want 2 drafts and 2 requests", len(files))
	}
	events, _ := w.store().AuditLog().Events(context.Background())
	counts := map[string]int{}
	for _, e := range events {
		counts[e.Kind]++
	}
	if counts["policy.decision"] != 3 || counts["experiment.drafted"] != 2 || counts["draft.refused"] != 1 {
		t.Errorf("audit kinds = %v", counts)
	}
	if !strings.Contains(w.read("report.json"), `"drafts"`) || strings.Contains(w.read("report.json"), `"drafts": []`) {
		t.Error("approved drafts belong in the report")
	}

	w2 := newWorld(t)
	w2.in.Config.Level = contracts.LevelDare
	w2.in.Config.Policy.BusinessHoursOnly = false
	w2.terraform(dbFact(t, contracts.ProviderTerraform, "aws_db_instance.t", false, ""))
	if res := w2.mustRun(Options{Only: []string{"terraform"}}); res.DraftsSkipped != 1 || res.DraftsWritten != 0 {
		t.Errorf("untagged Terraform resource without --default-env: %+v", res)
	}
}

func TestFailOnCountsFindingsAtOrAboveTheSeverity(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	for sev, want := range map[string]int{"low": 1, "high": 1, "critical": 0} {
		if got := w.mustRun(Options{FailOn: sev}).Failing; got != want {
			t.Errorf("--fail-on %s: failing = %d, want %d", sev, got, want)
		}
	}
	if got := w.mustRun(Options{}).Failing; got != 0 {
		t.Errorf("no --fail-on: failing = %d", got)
	}
}

func TestStorageLivesInTheStateDirectoryUnlessConfigured(t *testing.T) {
	cfg := config.Default()
	if got := storageURL(cfg, "/var/lib/timmy"); got != "sqlite:///var/lib/timmy/timmy.db" {
		t.Errorf("default storage = %s", got)
	}
	if got := storageURL(cfg, ".timmy"); got != "sqlite://.timmy/timmy.db" {
		t.Errorf("default state dir = %s", got)
	}
	cfg.Storage.URL = "postgres://u@h/db"
	if got := storageURL(cfg, "/var/lib/timmy"); got != "postgres://u@h/db" {
		t.Errorf("configured storage = %s", got)
	}
}

func TestScanFailsOnUnusableStorageAndOutput(t *testing.T) {
	blocked := newWorld(t)
	blocked.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	if err := os.MkdirAll(filepath.Dir(blocked.in.StateDir), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocked.in.StateDir, nil, 0o600); err != nil { // the state dir is a file
		t.Fatal(err)
	}
	if _, err := blocked.run(Options{}); err == nil {
		t.Error("an unusable state directory must fail the scan")
	}

	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	if err := os.WriteFile(w.in.Config.Outputs.OutDir, nil, 0o600); err != nil { // out_dir is a file
		t.Fatal(err)
	}
	if _, err := w.run(Options{}); err == nil || !strings.Contains(err.Error(), "out_dir") {
		t.Errorf("err = %v", err)
	}
}

func TestScanStopsWhenCancelled(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Run(ctx, w.in, Options{}); err == nil {
		t.Fatal("a cancelled scan must fail")
	}
}

func TestScanUsesTheRealRegistriesByDefault(t *testing.T) {
	in := Inputs{Config: config.Default(), StateDir: t.TempDir(), Clock: contracts.FixedClock(t0), Actor: "cli"}
	_, err := Run(context.Background(), in, Options{})
	if err == nil || !strings.Contains(err.Error(), "no checks are registered") && !strings.Contains(err.Error(), "no scouts are enabled") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Rerender(context.Background(), in, ReportOptions{}); err == nil {
		t.Fatal("no scan to report on")
	}
}

func TestScanStepsFailTheScanWhenMemoryBreaks(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	// A scout is handed the audit sink, which is the memory store: closing it
	// mid-scan makes every later recording step fail.
	w.in.Env.Scouts = func(string) (scout.Factory, bool) {
		return func(_ config.Config, env scout.Env) (scout.Scout, error) {
			return fakeScout{name: "aws", run: func(context.Context) { _ = env.Audit.(*memory.Store).Close() }}, nil
		}, true
	}
	_, err := w.run(Options{Only: []string{"aws"}})
	if err == nil {
		t.Fatal("a scan whose memory broke must fail")
	}
	if _, statErr := os.Stat(w.in.Config.Outputs.OutDir); !os.IsNotExist(statErr) {
		t.Error("no report may be written for a scan that was not recorded")
	}
}

func TestGroundedErrorSaysWhy(t *testing.T) {
	e := &GroundedError{State: killswitch.State{Grounded: true, Reason: "freeze", By: "sam"}}
	if want := e.State.Message(); e.Error() != want || !strings.Contains(want, "freeze") {
		t.Errorf("Error() = %q", e.Error())
	}
}

func TestReportAndScanFailOnUnusableSkillsAndState(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	file := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(file, nil, 0o600)
	w.in.Env.Skills = nil
	w.in.Config.LLM = config.LLM{Enabled: true, Models: []string{"fake/m"}}
	w.in.Config.Skills.Paths = []string{file}
	if _, err := w.run(Options{}); err == nil {
		t.Error("an unusable skills path must fail the scan")
	}

	blocked := newWorld(t)
	_ = os.MkdirAll(filepath.Dir(blocked.in.StateDir), 0o750)
	_ = os.WriteFile(blocked.in.StateDir, nil, 0o600)
	if _, err := Rerender(context.Background(), blocked.in, ReportOptions{}); err == nil {
		t.Error("report with an unusable state directory must fail")
	}
	bad := 9
	if _, err := Rerender(context.Background(), w.in, ReportOptions{Attitude: &bad}); err == nil {
		t.Error("report must validate attitude")
	}
}

func TestReportBeforeAnyScanIsAUsageError(t *testing.T) {
	w := newWorld(t)
	_, err := Rerender(context.Background(), w.in, ReportOptions{})
	if err == nil || cli.ExitCodeOf(err) != cli.ExitUsage || !strings.Contains(err.Error(), "run `timmy scan` first") {
		t.Fatalf("err = %v", err)
	}
}

func TestScanOpensTheEmbeddedSkillsWhenTheLLMIsOn(t *testing.T) {
	w := newWorld(t)
	f1 := dbFact(t, contracts.ProviderAWS, "db-a", false, "staging")
	w.aws(f1)
	bw := brainWorldFor(t, f1)
	w.in.Env.Skills = nil
	w.in.Config.LLM = config.LLM{Enabled: true, Models: []string{"fake/m"}}
	w.in.Config.Skills.Paths = nil
	w.in.Env.Getenv = func(k string) string { return map[string]string{"TIMMY_FAKE_LLM": "1"}[k] }
	w.in.Env.Fixtures = fixtureFS(t, bw.honest())
	res := w.mustRun(Options{})
	if !strings.Contains(w.read("report.md"), "model: ") || len(res.Warnings) != 0 {
		t.Errorf("the ranked story is missing: warnings %v\n%s", res.Warnings, w.read("report.md"))
	}
}

// brainWorldFor builds the fake model's answer for the single finding the check makes on fact.
func brainWorldFor(t *testing.T, fact contracts.Fact) brainWorld {
	t.Helper()
	f, err := brokenCheck{brokenMeta}.Run(contracts.NewFactIndex(fact))
	if err != nil || len(f) != 1 {
		t.Fatalf("findings = %v, %v", f, err)
	}
	return brainWorld{findings: f, facts: []contracts.Fact{fact}, ix: contracts.NewFactIndex(fact)}
}
