package githubaction

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/internal/scan"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var testNow = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

// rig is one action run: a workspace, a fake GitHub, a fake scan.
type rig struct {
	t         *testing.T
	ws        string
	gh        *fakeGitHub
	env       map[string]string
	cfg       config.Config
	scanIn    scan.Inputs
	scanOpts  scan.Options
	scans     int
	result    scan.Result
	scanErr   error
	reports   map[string]string // path -> content
	stdout    bytes.Buffer
	stderr    bytes.Buffer
	outputsAt string
	err       error // what the command returned; the real CLI prints it
}

func newRig(t *testing.T) *rig {
	t.Helper()
	gh, client := newFake(t)
	ws := t.TempDir()
	r := &rig{t: t, ws: ws, gh: gh, cfg: config.Default(), reports: map[string]string{
		"out/report.md":    "# Timmy's report\n\nGrade: D\n",
		"out/report.sarif": "{}",
	}}
	event := filepath.Join(ws, "event.json")
	r.write(event, `{"pull_request":{"number":7}}`)
	r.outputsAt = filepath.Join(ws, "github_output")
	r.env = map[string]string{
		"INPUT_TERRAFORM-PLAN-JSON": "infra/plan.json",
		"INPUT_GITHUB-TOKEN":        "s3cr3t-token",
		"GITHUB_API_URL":            client.BaseURL,
		"GITHUB_REPOSITORY":         "acme/infra",
		"GITHUB_EVENT_PATH":         event,
		"GITHUB_WORKSPACE":          ws,
		"GITHUB_OUTPUT":             r.outputsAt,
	}
	r.result = scan.Result{Grade: "D", Score: 61, Findings: 3, Reports: []string{"out/report.md", "out/report.sarif"}}
	return r
}

func (r *rig) write(path, content string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// run executes `timmy action` and returns its exit code.
func (r *rig) run() int {
	r.t.Helper()
	d := &cli.Deps{Config: r.cfg, StateDir: filepath.Join(r.ws, ".timmy"), Clock: contracts.FixedClock(testNow), Actor: "cli", Stdout: &r.stdout, Stderr: &r.stderr}
	env := Env{
		Getenv: func(k string) string { return r.env[k] },
		ReadFile: func(p string) ([]byte, error) {
			if c, ok := r.reports[p]; ok {
				return []byte(c), nil
			}
			return os.ReadFile(p)
		},
		Scan: func(_ context.Context, in scan.Inputs, o scan.Options) (scan.Result, error) {
			r.scans++
			r.scanIn, r.scanOpts = in, o
			return r.result, r.scanErr
		},
	}
	cmd := command(d, env)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs(nil)
	cmd.SetOut(&r.stdout)
	cmd.SetErr(&r.stderr)
	r.err = cmd.ExecuteContext(context.Background())
	return cli.ExitCodeOf(r.err)
}

func (r *rig) outputs() string {
	r.t.Helper()
	b, err := os.ReadFile(r.outputsAt)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.t.Fatal(err)
	}
	return string(b)
}

func TestActionScansPostsCommentAndWritesOutputs(t *testing.T) {
	r := newRig(t)
	r.env["INPUT_ATTITUDE"] = "3"
	r.env["INPUT_FAIL-ON"] = "critical"
	if code := r.run(); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, r.stdout.String(), r.stderr.String())
	}

	two := 3
	wantOpts := scan.Options{Plans: []string{filepath.Join(r.ws, "infra", "plan.json")}, Attitude: &two, FailOn: "critical", Formats: []string{"md", "sarif"}}
	if diff := cmp.Diff(wantOpts, r.scanOpts); diff != "" {
		t.Errorf("scan options (-want +got):\n%s", diff)
	}
	if r.scanIn.Config.Level != contracts.LevelTattletale {
		t.Errorf("the action must default to level 0, got %v", r.scanIn.Config.Level)
	}
	if r.scanIn.StateDir != filepath.Join(r.ws, ".timmy") || !r.scanIn.Clock.Now().Equal(testNow) {
		t.Errorf("scan inputs: %+v", r.scanIn)
	}

	if len(r.gh.comments) != 1 || !strings.HasPrefix(r.gh.comments[0].Body, Marker) || !strings.Contains(r.gh.comments[0].Body, "Timmy's report") {
		t.Fatalf("comments = %+v", r.gh.comments)
	}
	if diff := cmp.Diff("grade=D\nfindings=3\nsarif-file=out/report.sarif\n", r.outputs()); diff != "" {
		t.Errorf("outputs (-want +got):\n%s", diff)
	}
	if !strings.Contains(r.stdout.String(), "Grade: D (61/100)") || !strings.Contains(r.stdout.String(), "https://example.test/c/") {
		t.Errorf("stdout:\n%s", r.stdout.String())
	}
	if all := r.stdout.String() + r.stderr.String(); strings.Contains(all, "s3cr3t-token") {
		t.Error("token leaked to the log")
	}
}

func TestActionUpdatesItsCommentOnTheNextRun(t *testing.T) {
	r := newRig(t)
	r.run()
	r.reports["out/report.md"] = "# Timmy's report\n\nGrade: B\n"
	r.stdout.Reset()
	if code := r.run(); code != 0 {
		t.Fatalf("exit %d: %s", code, r.stderr.String())
	}
	if len(r.gh.comments) != 1 || !strings.Contains(r.gh.comments[0].Body, "Grade: B") {
		t.Errorf("comments = %+v", r.gh.comments)
	}
}

func TestActionSkipsTheCommentWithoutAPullRequest(t *testing.T) {
	for name, event := range map[string]string{"push": `{"ref":"refs/heads/main"}`, "none": ""} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if event == "" {
				delete(r.env, "GITHUB_EVENT_PATH")
			} else {
				r.write(r.env["GITHUB_EVENT_PATH"], event)
			}
			if code := r.run(); code != 0 {
				t.Fatalf("exit %d: %s", code, r.stderr.String())
			}
			if len(r.gh.requests) != 0 {
				t.Errorf("API calls: %v", r.gh.requests)
			}
			if !strings.Contains(r.stdout.String(), "::notice::") {
				t.Errorf("no notice:\n%s", r.stdout.String())
			}
		})
	}
}

func TestActionCommentFalseNeverTouchesTheAPI(t *testing.T) {
	r := newRig(t)
	r.env["INPUT_COMMENT"] = "false"
	r.env["GITHUB_EVENT_PATH"] = "/nonexistent"
	if code := r.run(); code != 0 {
		t.Fatalf("exit %d: %s", code, r.stderr.String())
	}
	if len(r.gh.requests) != 0 {
		t.Errorf("API calls: %v", r.gh.requests)
	}
}

func TestActionSarifFalseSkipsTheFile(t *testing.T) {
	r := newRig(t)
	r.env["INPUT_SARIF"] = "false"
	r.env["INPUT_COMMENT"] = "false"
	r.result.Reports = []string{"out/report.md"}
	if code := r.run(); code != 0 {
		t.Fatalf("exit %d: %s", code, r.stderr.String())
	}
	if diff := cmp.Diff([]string{"md"}, r.scanOpts.Formats); diff != "" {
		t.Errorf("formats (-want +got):\n%s", diff)
	}
	if strings.Contains(r.outputs(), "sarif-file") {
		t.Errorf("outputs:\n%s", r.outputs())
	}
}

func TestActionKeepsTheConfiguredFormats(t *testing.T) {
	r := newRig(t)
	r.env["INPUT_COMMENT"] = "false"
	r.cfg.Outputs.Formats = []string{"html", "md"}
	r.run()
	if diff := cmp.Diff([]string{"html", "md", "sarif"}, r.scanOpts.Formats); diff != "" {
		t.Errorf("formats (-want +got):\n%s", diff)
	}
}

func TestActionFailsAtFailOnAfterCommenting(t *testing.T) {
	r := newRig(t)
	r.env["INPUT_FAIL-ON"] = "high"
	r.result.Failing = 2
	if code := r.run(); code != cli.ExitFindings {
		t.Fatalf("exit %d, want %d", code, cli.ExitFindings)
	}
	if len(r.gh.comments) != 1 || !strings.Contains(r.outputs(), "grade=D") {
		t.Errorf("comment and outputs must still be written: %+v / %q", r.gh.comments, r.outputs())
	}
}

func TestActionLoadsTheConfigInput(t *testing.T) {
	r := newRig(t)
	r.env["INPUT_COMMENT"] = "false"
	r.env["INPUT_CONFIG"] = "conf/timmy.yaml"
	r.write(filepath.Join(r.ws, "conf", "timmy.yaml"), "level: 1\nenvironments:\n  staging: {}\nattitude: 2\n")
	if code := r.run(); code != 0 {
		t.Fatalf("exit %d: %s", code, r.stderr.String())
	}
	if r.scanIn.Config.Level != contracts.LevelDare || r.scanIn.Config.Attitude != 2 {
		t.Errorf("config: level %v attitude %d", r.scanIn.Config.Level, r.scanIn.Config.Attitude)
	}
	if r.scanOpts.Attitude != nil {
		t.Errorf("attitude override without an input: %d", *r.scanOpts.Attitude)
	}
}

func TestActionFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(r *rig)
		code  int
		want  string
	}{
		"no plan":         {func(r *rig) { delete(r.env, "INPUT_TERRAFORM-PLAN-JSON") }, cli.ExitUsage, "terraform-plan-json"},
		"missing config":  {func(r *rig) { r.env["INPUT_CONFIG"] = "nope.yaml" }, cli.ExitError, "nope.yaml"},
		"scan fails":      {func(r *rig) { r.scanErr = errors.New("boom") }, cli.ExitError, "boom"},
		"usage from scan": {func(r *rig) { r.scanErr = cli.UsageError(errors.New("bad plan")) }, cli.ExitUsage, "bad plan"},
		"grounded": {func(r *rig) {
			r.scanErr = &scan.GroundedError{State: killswitch.State{Grounded: true, Reason: "enough"}}
		}, cli.ExitGrounded, "grounded"},
		"no markdown report": {func(r *rig) { r.result.Reports = []string{"out/report.sarif"} }, cli.ExitError, "report.md"},
		"no sarif report":    {func(r *rig) { r.result.Reports = []string{"out/report.md"} }, cli.ExitError, "report.sarif"},
		"unreadable report":  {func(r *rig) { r.result.Reports = []string{"out/gone/report.md"} }, cli.ExitError, "report.md"},
		"no token":           {func(r *rig) { delete(r.env, "INPUT_GITHUB-TOKEN") }, cli.ExitError, "github-token"},
		"no repository":      {func(r *rig) { delete(r.env, "GITHUB_REPOSITORY") }, cli.ExitError, "GITHUB_REPOSITORY"},
		"bad event":          {func(r *rig) { r.write(r.env["GITHUB_EVENT_PATH"], "{") }, cli.ExitError, "event"},
		"unreadable event":   {func(r *rig) { r.env["GITHUB_EVENT_PATH"] = filepath.Join(r.ws, "missing.json") }, cli.ExitError, "event"},
		"output newline":     {func(r *rig) { r.result.Grade = "A\nsarif-file=/etc/passwd" }, cli.ExitError, "GITHUB_OUTPUT"},
		"output unwritable":  {func(r *rig) { r.env["GITHUB_OUTPUT"] = filepath.Join(r.ws, "no", "dir", "out") }, cli.ExitError, "GITHUB_OUTPUT"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			tc.setup(r)
			code := r.run()
			if code != tc.code {
				t.Errorf("exit %d, want %d\n%s", code, tc.code, r.stderr.String())
			}
			if tc.code == cli.ExitGrounded {
				return
			}
			if got := fmt.Sprint(r.err); !strings.Contains(got, tc.want) {
				t.Errorf("output does not mention %q:\n%s", tc.want, got)
			}
		})
	}
}

func TestActionCommentFailureIsAWarningNotAFailure(t *testing.T) {
	r := newRig(t)
	r.gh.fail["GET /repos/acme/infra/issues/7/comments"] = http.StatusForbidden
	if code := r.run(); code != 0 {
		t.Fatalf("exit %d: %s", code, r.stderr.String())
	}
	out := r.stdout.String()
	if !strings.Contains(out, "::warning::") || !strings.Contains(out, "403") || strings.Contains(out, "s3cr3t-token") {
		t.Errorf("stdout:\n%s", out)
	}
	if !strings.Contains(r.outputs(), "grade=D") {
		t.Errorf("outputs still expected: %q", r.outputs())
	}
}

func TestActionDefaultsTheAPIURLAndWorkspace(t *testing.T) {
	if got := apiURL(func(string) string { return "" }); got != "https://api.github.com" {
		t.Errorf("api url = %q", got)
	}
	if got := workspace(func(string) string { return "" }); got != "." {
		t.Errorf("workspace = %q", got)
	}
}

func TestRegisteredCommandIsNamedAction(t *testing.T) {
	cmd := command(&cli.Deps{}, osEnv())
	if cmd.Name() != "action" || cmd.Args == nil {
		t.Errorf("command = %q", cmd.Use)
	}
}

func TestActionWithoutGitHubOutputWritesNoFile(t *testing.T) {
	r := newRig(t)
	r.env["INPUT_COMMENT"] = "false"
	delete(r.env, "GITHUB_OUTPUT")
	if code := r.run(); code != 0 {
		t.Fatalf("exit %d: %s", code, r.stderr.String())
	}
	if _, err := os.Stat(r.outputsAt); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("output file written: %v", err)
	}
}

func TestActionMakesReportsReadableByTheRunnerUser(t *testing.T) {
	// The container may run as another user than the runner, which must read the
	// reports (upload-sarif); scan writes them 0600 in a 0750 directory.
	r := newRig(t)
	r.env["INPUT_COMMENT"] = "false"
	dir := filepath.Join(r.ws, "out")
	md, sarif := filepath.Join(dir, "report.md"), filepath.Join(dir, "report.sarif")
	r.write(md, "# report")
	r.write(sarif, "{}")
	for _, p := range []string{md, sarif} {
		if err := os.Chmod(p, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	r.result.Reports = []string{md, sarif}
	if code := r.run(); code != 0 {
		t.Fatalf("exit %d: %v", code, r.err)
	}
	for path, want := range map[string]os.FileMode{md: 0o644, sarif: 0o644, dir: 0o755} {
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %v", path, st.Mode().Perm(), err, want)
		}
	}
	if strings.Contains(r.stdout.String(), "::warning::") {
		t.Errorf("unexpected warning:\n%s", r.stdout.String())
	}
}

func TestActionWarnsWhenReportsCannotBeMadeReadable(t *testing.T) {
	r := newRig(t) // the fake report paths do not exist on disk
	r.env["INPUT_COMMENT"] = "false"
	if code := r.run(); code != 0 {
		t.Fatalf("exit %d: %v", code, r.err)
	}
	if !strings.Contains(r.stdout.String(), "::warning::Could not make the reports readable") {
		t.Errorf("stdout:\n%s", r.stdout.String())
	}
}

func TestActionKeepsItsStateOutOfTheWorkspace(t *testing.T) {
	r := newRig(t)
	r.env["INPUT_COMMENT"] = "false"
	r.env["RUNNER_TEMP"] = "/runner/tmp"
	r.run()
	if want := filepath.Join("/runner/tmp", "timmy"); r.scanIn.StateDir != want {
		t.Errorf("state dir = %q, want %q", r.scanIn.StateDir, want)
	}
}
