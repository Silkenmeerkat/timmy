package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/internal/registry"
	"github.com/Silkenmeerkat/timmy/internal/version"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var now = time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)

type harness struct {
	t        *testing.T
	dir      string
	stateDir string
	rec      *audit.Recorder
	cmds     *registry.Registry[Factory]
	env      map[string]string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	return &harness{t: t, dir: dir, stateDir: filepath.Join(dir, ".timmy"), rec: &audit.Recorder{}, cmds: registry.New[Factory](), env: map[string]string{"USER": "sam"}}
}

type result struct {
	code           int
	stdout, stderr string
}

func (h *harness) run(args ...string) result {
	h.t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), args, options{
		Stdout:   &out,
		Stderr:   &errb,
		Clock:    contracts.FixedClock(now),
		Audit:    h.rec,
		Commands: h.cmds,
		Getenv:   func(k string) string { return h.env[k] },
	})
	return result{code: code, stdout: out.String(), stderr: errb.String()}
}

func (h *harness) writeConfig(name, body string) string {
	h.t.Helper()
	p := filepath.Join(h.dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		h.t.Fatal(err)
	}
	return p
}

func wantCode(t *testing.T, r result, code int) {
	t.Helper()
	if r.code != code {
		t.Fatalf("exit code = %d, want %d\nstdout: %s\nstderr: %s", r.code, code, r.stdout, r.stderr)
	}
}

func TestVersion(t *testing.T) {
	h := newHarness(t)
	r := h.run("version")
	wantCode(t, r, ExitOK)
	if strings.TrimSpace(r.stdout) != version.String() {
		t.Fatalf("stdout = %q", r.stdout)
	}
}

func TestStubsReportNotImplemented(t *testing.T) {
	for _, args := range [][]string{
		{"scan"}, {"report"}, {"draft", "abc"}, {"checks", "list"},
		{"models", "stats"}, {"skills", "lint"}, {"skills", "eval", "x"}, {"skills", "baseline", "x"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			h := newHarness(t)
			r := h.run(args...)
			wantCode(t, r, ExitNotImplemented)
			if !strings.Contains(r.stderr, "timmy "+args[0]) {
				t.Errorf("stderr should name the command: %q", r.stderr)
			}
			if !strings.Contains(r.stderr, "not implemented yet") {
				t.Errorf("stderr = %q", r.stderr)
			}
		})
	}
}

func TestGroundedBlocksEveryOtherCommand(t *testing.T) {
	h := newHarness(t)
	r := h.run("--state-dir", h.stateDir, "grounded", "--reason", "prod freeze")
	wantCode(t, r, ExitOK)
	if !strings.Contains(r.stdout, "grounded") {
		t.Errorf("grounded output: %q", r.stdout)
	}
	st := killswitch.Switch{Dir: h.stateDir}.Status()
	if !st.Grounded || st.Reason != "prod freeze" || st.By != "user:sam" || !st.At.Equal(now) {
		t.Fatalf("lock file state: %+v", st)
	}
	if kinds := h.rec.Kinds(); len(kinds) != 1 || kinds[0] != "killswitch.engaged" {
		t.Fatalf("audit kinds = %v", kinds)
	}
	if got := h.rec.Events()[0].Payload["reason"]; got != "prod freeze" {
		t.Errorf("audit payload reason = %v", got)
	}

	for _, args := range [][]string{{"scan"}, {"report"}, {"draft", "x"}, {"checks", "list"}} {
		r := h.run(append([]string{"--state-dir", h.stateDir}, args...)...)
		wantCode(t, r, ExitGrounded)
		if !strings.Contains(r.stderr, "Timmy is grounded: prod freeze") {
			t.Errorf("%v stderr = %q", args, r.stderr)
		}
	}

	// These still work while grounded.
	wantCode(t, h.run("--state-dir", h.stateDir, "version"), ExitOK)
	wantCode(t, h.run("--state-dir", h.stateDir, "help"), ExitOK)
	wantCode(t, h.run("--state-dir", h.stateDir, "grounded"), ExitOK)

	r = h.run("--state-dir", h.stateDir, "ungrounded")
	wantCode(t, r, ExitOK)
	if (killswitch.Switch{Dir: h.stateDir}).Status().Grounded {
		t.Fatal("ungrounded must release the lock")
	}
	if kinds := h.rec.Kinds(); kinds[len(kinds)-1] != "killswitch.released" {
		t.Fatalf("audit kinds = %v", kinds)
	}
	wantCode(t, h.run("--state-dir", h.stateDir, "scan"), ExitNotImplemented)
}

func TestGroundedDefaultsWithoutUserOrReason(t *testing.T) {
	h := newHarness(t)
	h.env = map[string]string{}
	wantCode(t, h.run("grounded"), ExitOK)
	st := killswitch.Switch{Dir: filepath.Join(h.dir, ".timmy")}.Status()
	if !st.Grounded || st.By != "cli" {
		t.Fatalf("default state dir and actor: %+v", st)
	}
}

func TestKillSwitchErrors(t *testing.T) {
	h := newHarness(t)
	file := h.writeConfig("not-a-dir", "")
	r := h.run("--state-dir", file, "grounded")
	wantCode(t, r, ExitError)
	if !strings.Contains(r.stderr, "killswitch") {
		t.Errorf("stderr = %q", r.stderr)
	}

	lockDir := filepath.Join(h.dir, "s")
	_ = os.MkdirAll(filepath.Join(lockDir, killswitch.FileName, "x"), 0o700)
	wantCode(t, h.run("--state-dir", lockDir, "ungrounded"), ExitError)
}

func TestAuditFailureFailsTheCommand(t *testing.T) {
	for _, cmd := range []string{"grounded", "ungrounded"} {
		h := newHarness(t)
		var out, errb bytes.Buffer
		code := run(context.Background(), []string{cmd}, options{
			Stdout: &out, Stderr: &errb, Clock: contracts.FixedClock(now),
			Audit: failingSink{}, Commands: h.cmds, Getenv: func(string) string { return "" },
		})
		if code != ExitError || !strings.Contains(errb.String(), "audit down") {
			t.Fatalf("%s: code=%d stderr=%q", cmd, code, errb.String())
		}
	}
}

type failingSink struct{}

func (failingSink) Audit(contracts.AuditEvent) error { return fmt.Errorf("audit down") }

func TestUsageErrors(t *testing.T) {
	h := newHarness(t)
	wantCode(t, h.run("explode"), ExitUsage)
	wantCode(t, h.run("scan", "--no-such-flag"), ExitUsage)
	r := h.run("--help")
	wantCode(t, r, ExitOK)
	for _, c := range []string{"scan", "report", "draft", "grounded", "ungrounded", "checks", "version"} {
		if !strings.Contains(r.stdout, c) {
			t.Errorf("help should list %q", c)
		}
	}
}

func TestConfigLoading(t *testing.T) {
	t.Run("explicit missing file", func(t *testing.T) {
		h := newHarness(t)
		r := h.run("--config", "nope.yaml", "scan")
		wantCode(t, r, ExitError)
		if !strings.Contains(r.stderr, "nope.yaml") {
			t.Errorf("stderr = %q", r.stderr)
		}
	})
	t.Run("explicit invalid file", func(t *testing.T) {
		h := newHarness(t)
		p := h.writeConfig("bad.yaml", "level: 3\n")
		r := h.run("--config", p, "scan")
		wantCode(t, r, ExitError)
		if !strings.Contains(r.stderr, "not available in v0.1") {
			t.Errorf("stderr = %q", r.stderr)
		}
	})
	t.Run("default file in cwd is used", func(t *testing.T) {
		h := newHarness(t)
		h.writeConfig("timmy.yaml", "level: 2\n")
		wantCode(t, h.run("scan"), ExitError)
	})
	t.Run("no file means defaults", func(t *testing.T) {
		h := newHarness(t)
		wantCode(t, h.run("scan"), ExitNotImplemented)
	})
	t.Run("version ignores a broken config", func(t *testing.T) {
		h := newHarness(t)
		h.writeConfig("timmy.yaml", "level: 9\n")
		wantCode(t, h.run("version"), ExitOK)
	})
}

func TestRegisteredCommandsReplaceStubsAndSeeDeps(t *testing.T) {
	h := newHarness(t)
	p := h.writeConfig("c.yaml", "attitude: 3\n")
	h.cmds.Register("scan", func(d *Deps) *cobra.Command {
		return &cobra.Command{Use: "scan", RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(d.Stdout, "attitude=%d state=%s actor=%s now=%s", d.Config.Attitude, filepath.Base(d.StateDir), d.Actor, d.Clock.Now().Format(time.RFC3339))
			return err
		}}
	})
	h.cmds.Register("extra", func(d *Deps) *cobra.Command {
		return &cobra.Command{Use: "extra", RunE: func(*cobra.Command, []string) error { return fmt.Errorf("boom") }}
	})

	r := h.run("--config", p, "--state-dir", h.stateDir, "scan")
	wantCode(t, r, ExitOK)
	if r.stdout != "attitude=3 state=.timmy actor=user:sam now=2026-05-06T07:08:09Z" {
		t.Fatalf("stdout = %q", r.stdout)
	}
	r = h.run("extra")
	wantCode(t, r, ExitError)
	if !strings.Contains(r.stderr, "timmy: boom") {
		t.Fatalf("stderr = %q", r.stderr)
	}
}

func TestMainUsesRealDependencies(t *testing.T) {
	t.Chdir(t.TempDir())
	var out, errb bytes.Buffer
	if code := Main(context.Background(), []string{"version"}, &out, &errb); code != ExitOK {
		t.Fatalf("code = %d, stderr = %q", code, errb.String())
	}
	if !strings.Contains(out.String(), version.Name) {
		t.Fatalf("stdout = %q", out.String())
	}
}

func TestRegisterUsesGlobalRegistry(t *testing.T) {
	Register("test-global", func(*Deps) *cobra.Command { return &cobra.Command{Use: "test-global"} })
	if _, ok := globalCommands.Get("test-global"); !ok {
		t.Fatal("Register must add to the global registry")
	}
}

func TestUsageErrorExitsWithUsageCode(t *testing.T) {
	h := newHarness(t)
	h.cmds.Register("picky", func(d *Deps) *cobra.Command {
		return &cobra.Command{Use: "picky", RunE: func(*cobra.Command, []string) error {
			return UsageError(fmt.Errorf("unknown format %q", "xml"))
		}}
	})
	r := h.run("picky")
	wantCode(t, r, ExitUsage)
	if !strings.Contains(r.stderr, `timmy: unknown format "xml"`) {
		t.Fatalf("stderr = %q", r.stderr)
	}
}

func TestExitWithSetsTheExitCodeAndPrintsTheError(t *testing.T) {
	h := newHarness(t)
	h.cmds.Register("gate", func(d *Deps) *cobra.Command {
		return &cobra.Command{Use: "gate", RunE: func(*cobra.Command, []string) error {
			return ExitWith(ExitFindings, fmt.Errorf("2 findings at or above high"))
		}}
	})
	r := h.run("gate")
	wantCode(t, r, ExitFindings)
	if ExitFindings == ExitOK || ExitFindings == ExitError || ExitFindings == ExitUsage || ExitFindings == ExitGrounded || ExitFindings == ExitNotImplemented {
		t.Fatalf("ExitFindings = %d collides with another exit code", ExitFindings)
	}
	if !strings.Contains(r.stderr, "timmy: 2 findings at or above high") {
		t.Fatalf("stderr = %q", r.stderr)
	}
}

func TestClockFromEnvHonoursSourceDateEpoch(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "SOURCE_DATE_EPOCH" {
				return v
			}
			return ""
		}
	}
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if got := clockFromEnv(env(fmt.Sprint(want.Unix()))).Now(); !got.Equal(want) || got.Location() != time.UTC {
		t.Errorf("SOURCE_DATE_EPOCH clock = %v, want %v UTC", got, want)
	}
	for _, v := range []string{"", "soon", "-1x"} {
		if _, ok := clockFromEnv(env(v)).(contracts.SystemClock); !ok {
			t.Errorf("SOURCE_DATE_EPOCH=%q must fall back to the system clock", v)
		}
	}
}

func TestExitCodeOf(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want int
	}{
		"nil":       {nil, ExitOK},
		"plain":     {fmt.Errorf("boom"), ExitError},
		"usage":     {UsageError(fmt.Errorf("bad flag")), ExitUsage},
		"with code": {ExitWith(ExitFindings, fmt.Errorf("x")), ExitFindings},
		"wrapped":   {fmt.Errorf("outer: %w", ExitWith(ExitGrounded, fmt.Errorf("x"))), ExitGrounded},
	} {
		if got := ExitCodeOf(tc.err); got != tc.want {
			t.Errorf("%s: ExitCodeOf = %d, want %d", name, got, tc.want)
		}
	}
}
