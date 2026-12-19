package scan

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// cmdRun runs a scan or report command against the world and returns what it printed.
func (w *world) cmdRun(factory func(*cli.Deps, Env) *cobra.Command, args ...string) (stdout, stderr string, err error) {
	w.t.Helper()
	var out, errb bytes.Buffer
	d := &cli.Deps{Config: w.in.Config, StateDir: w.in.StateDir, Clock: w.in.Clock, Actor: w.in.Actor, Stdout: &out, Stderr: &errb}
	cmd := factory(d, w.in.Env)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errb.String(), err
}

func TestScanAndReportReplaceTheStubs(t *testing.T) {
	for name, flag := range map[string]string{"scan": "--default-env", "report": "--format"} {
		var out, errb bytes.Buffer
		if code := cli.Main(context.Background(), []string{name, "--help"}, &out, &errb); code != cli.ExitOK || !strings.Contains(out.String(), flag) {
			t.Errorf("%s --help: exit %d, output %q, stderr %q", name, code, out.String(), errb.String())
		}
	}
}

func TestScanPrintsASummaryAndTheReportPaths(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	w.terraform(dbFact(t, contracts.ProviderTerraform, "aws_db_instance.t", false, ""))
	out, errOut, err := w.cmdRun(scanCommand, "--default-env", "staging")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Scanned aws, terraform: 2 facts, 2 findings (high 2)",
		"Grade: B (80/100)", "Since last time: 2 new, 0 seen again, 0 fixed",
		filepath.Join(w.in.Config.Outputs.OutDir, "report.md"),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if errOut != "" {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestScanFlagsReachTheScan(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	plan := filepath.Join(t.TempDir(), "p.json")
	out, _, err := w.cmdRun(scanCommand, "--only", "aws", "--attitude", "3", "--format", "json", "--plan", plan)
	if err == nil || cli.ExitCodeOf(err) != cli.ExitUsage {
		t.Fatalf("--plan with --only aws must be a usage error, got %v", err)
	}
	out, _, err = w.cmdRun(scanCommand, "--only", "aws", "--attitude", "3", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "report.json") || strings.Contains(out, "report.md") || !strings.Contains(w.read("report.json"), `"attitude": 3`) {
		t.Errorf("flags ignored:\n%s", out)
	}
}

func TestScanShowsWarningsAndCheckErrorsOnStderr(t *testing.T) {
	w := newWorld(t)
	w.in.Env.Checks = func() []check.Check { return []check.Check{brokenCheck{brokenMeta}, panickyCheck{}} }
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	w.scouts["terraform"].err = errors.New("plan unreadable")
	_, errOut, err := w.cmdRun(scanCommand)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"warning: terraform scout: plan unreadable", "check error: check test.panics"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
}

func TestScanSummaryCountsDraftsAtLevelOne(t *testing.T) {
	w := newWorld(t)
	w.in.Config.Level = contracts.LevelDare
	w.in.Config.Policy.BusinessHoursOnly = false
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"), dbFact(t, contracts.ProviderAWS, "db-p", false, "prod"))
	out, _, err := w.cmdRun(scanCommand, "--only", "aws")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Drafts: 1 written, 1 refused by the Referee, 0 skipped") {
		t.Errorf("stdout:\n%s", out)
	}
	w2 := newWorld(t)
	w2.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	out, _, _ = w2.cmdRun(scanCommand, "--only", "aws")
	if strings.Contains(out, "Drafts:") {
		t.Errorf("level 0 prints no drafts line:\n%s", out)
	}
}

func TestScanFailOnExitsWithFindings(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	_, _, err := w.cmdRun(scanCommand, "--only", "aws", "--fail-on", "high")
	if cli.ExitCodeOf(err) != cli.ExitFindings || !strings.Contains(err.Error(), "1 finding at or above high") {
		t.Fatalf("err = %v (exit %d)", err, cli.ExitCodeOf(err))
	}
	if _, _, err := w.cmdRun(scanCommand, "--only", "aws", "--fail-on", "critical"); err != nil {
		t.Errorf("nothing is critical: %v", err)
	}
}

func TestGroundedScanExitsThree(t *testing.T) {
	w := newWorld(t)
	_ = (killswitch.Switch{Dir: w.in.StateDir}).Engage("freeze", "sam", t0)
	_, errOut, err := w.cmdRun(scanCommand)
	if cli.ExitCodeOf(err) != cli.ExitGrounded || !strings.Contains(errOut, "Timmy is grounded: freeze") {
		t.Errorf("exit %d, stderr %q", cli.ExitCodeOf(err), errOut)
	}
}

func TestReportRendersTheLastScanAgain(t *testing.T) {
	w := newWorld(t)
	w.aws(dbFact(t, contracts.ProviderAWS, "db-a", false, "staging"))
	if _, _, err := w.cmdRun(scanCommand, "--only", "aws"); err != nil {
		t.Fatal(err)
	}
	before := w.read("report.md")
	if err := os.RemoveAll(w.in.Config.Outputs.OutDir); err != nil {
		t.Fatal(err)
	}
	w.aws() // a rescan would find nothing: report must not rescan
	out, _, err := w.cmdRun(reportCommand, "--format", "md,json")
	if err != nil {
		t.Fatal(err)
	}
	if w.read("report.md") != before {
		t.Error("report differs from the scan's")
	}
	for _, want := range []string{"Scan 1: 1 fact, 1 finding (high 1)", "report.json"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
}

func TestReportBeforeAScanFails(t *testing.T) {
	w := newWorld(t)
	_, _, err := w.cmdRun(reportCommand, "--attitude", "2")
	if cli.ExitCodeOf(err) != cli.ExitUsage {
		t.Errorf("err = %v", err)
	}
}

func TestOSEnvReadsTheProcessEnvironment(t *testing.T) {
	t.Setenv("TIMMY_LLM_FIXTURES", t.TempDir())
	t.Setenv("TIMMY_TEST_VAR", "x")
	e := osEnv()
	if e.Getenv("TIMMY_TEST_VAR") != "x" || e.Fixtures == nil {
		t.Errorf("env = %+v", e)
	}
	t.Setenv("TIMMY_LLM_FIXTURES", "")
	if osEnv().Fixtures != nil {
		t.Error("no fixtures dir, no fixtures")
	}
}

func TestSeveritiesListMostSevereFirst(t *testing.T) {
	got := severities(map[contracts.Severity]int{contracts.SeverityLow: 3, contracts.SeverityCritical: 1, contracts.SeverityMedium: 0})
	if got != "critical 1, low 3" {
		t.Errorf("severities = %q", got)
	}
	if got := severities(nil); got != "none" {
		t.Errorf("severities(nil) = %q", got)
	}
}
