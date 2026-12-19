// Package cli is Timmy's command-line interface.
//
// The root command enforces the kill switch and loads configuration before
// any subcommand runs. Work packages provide subcommands by calling Register
// from init(); a registered command replaces the M0 stub of the same name.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/internal/registry"
	"github.com/Silkenmeerkat/timmy/internal/version"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Exit codes.
const (
	ExitOK             = 0
	ExitError          = 1
	ExitUsage          = 2
	ExitGrounded       = 3
	ExitNotImplemented = 4
	// ExitFindings means a scan finished but found problems at or above --fail-on.
	ExitFindings = 5
)

const (
	defaultConfig   = "timmy.yaml"
	defaultStateDir = ".timmy"
	// ignoreGrounded marks commands that must work while Timmy is grounded.
	// They also skip config loading so a broken config cannot lock you out.
	ignoreGrounded = "timmy/ignore-grounded"
)

// Deps is what subcommands receive. Fields are populated before RunE runs.
type Deps struct {
	Config   config.Config
	StateDir string
	Clock    contracts.Clock
	Audit    audit.Sink
	Actor    string // "user:<name>" or "cli"
	Stdout   io.Writer
	Stderr   io.Writer
}

// Factory builds a subcommand bound to deps.
type Factory func(d *Deps) *cobra.Command

var globalCommands = registry.New[Factory]()

// Register adds a subcommand factory to the global registry.
func Register(name string, f Factory) { globalCommands.Register(name, f) }

type options struct {
	Stdout, Stderr io.Writer
	Clock          contracts.Clock
	Audit          audit.Sink
	Commands       *registry.Registry[Factory]
	Getenv         func(string) string
}

// Main runs Timmy with real dependencies and returns the process exit code.
func Main(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return run(ctx, args, options{
		Stdout: stdout, Stderr: stderr,
		Clock:    clockFromEnv(os.Getenv),
		Audit:    audit.Discard{}, // commands that keep an audit trail open the memory store themselves
		Commands: globalCommands,
		Getenv:   os.Getenv,
	})
}

// clockFromEnv is the system clock, or a fixed one when SOURCE_DATE_EPOCH (the
// reproducible-builds convention: Unix seconds) is set, so tests and CI can
// produce identical reports.
func clockFromEnv(getenv func(string) string) contracts.Clock {
	secs, err := strconv.ParseInt(getenv("SOURCE_DATE_EPOCH"), 10, 64)
	if err != nil {
		return contracts.SystemClock{}
	}
	return contracts.FixedClock(time.Unix(secs, 0).UTC())
}

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }

func withCode(code int, err error) error { return &exitError{code: code, err: err} }

// ExitWith makes the process exit with code after printing err, for commands
// whose outcome is neither success nor a plain failure (for example ExitFindings).
func ExitWith(code int, err error) error { return withCode(code, err) }

// UsageError marks err as a usage mistake (bad flag value, wrong arguments): the
// process exits with ExitUsage.
func UsageError(err error) error { return withCode(ExitUsage, err) }

func run(ctx context.Context, args []string, o options) int {
	d := &Deps{Clock: o.Clock, Audit: o.Audit, Stdout: o.Stdout, Stderr: o.Stderr, Actor: "cli"}
	if u := o.Getenv("USER"); u != "" {
		d.Actor = "user:" + u
	}
	root := newRoot(d, o.Commands)
	root.SetArgs(args)
	root.SetOut(o.Stdout)
	root.SetErr(o.Stderr)
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()

	if _, _, err := root.Find(args); err != nil {
		fmt.Fprintf(o.Stderr, "timmy: %v\n", err)
		return ExitUsage
	}
	err := root.ExecuteContext(ctx)
	if err == nil {
		return ExitOK
	}
	code := ExitCodeOf(err)
	if code != ExitGrounded { // the grounded message is printed by the pre-run hook
		fmt.Fprintf(o.Stderr, "timmy: %v\n", err)
	}
	return code
}

func newRoot(d *Deps, cmds *registry.Registry[Factory]) *cobra.Command {
	var configPath string
	root := &cobra.Command{
		Use:           version.Name,
		Short:         "Timmy scans your infrastructure and tattles on how he'd take it down.",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if skipsChecks(cmd) {
				return nil
			}
			if st := (killswitch.Switch{Dir: d.StateDir}).Status(); st.Grounded {
				fmt.Fprintln(d.Stderr, st.Message())
				return withCode(ExitGrounded, errors.New("grounded"))
			}
			cfg, err := loadConfig(configPath, cmd.Flags().Changed("config"))
			if err != nil {
				return err
			}
			d.Config = cfg
			return nil
		},
	}
	root.PersistentFlags().StringVar(&configPath, "config", defaultConfig, "path to timmy.yaml")
	root.PersistentFlags().StringVar(&d.StateDir, "state-dir", defaultStateDir, "directory for Timmy's state (kill switch, database)")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return withCode(ExitUsage, err) })

	builtins := map[string]Factory{
		"scan":       stub("scan", "Snoop on your infrastructure and tattle"),
		"report":     stub("report", "Re-render the last scan without rescanning"),
		"draft":      stub("draft <finding-id>", "Draft an experiment for a finding (level 1)"),
		"checks":     group("checks", "Inspect checks", stub("list", "List every check")),
		"models":     group("models", "Inspect the model router", stub("stats", "Show Timmy's favorite brains")),
		"skills":     group("skills", "Lint and evaluate Agent Skills", stub("lint", "Lint skills"), stub("eval <name>", "Run a skill's evals"), stub("baseline <name>", "Run evals with no skill loaded")),
		"grounded":   groundedCmd,
		"ungrounded": ungroundedCmd,
		"version":    versionCmd,
	}
	for _, name := range cmds.Names() {
		builtins[name], _ = cmds.Get(name)
	}
	for _, f := range builtins {
		root.AddCommand(f(d))
	}
	return root
}

func skipsChecks(cmd *cobra.Command) bool {
	switch cmd.Name() {
	case "help", "completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
		return true
	}
	return cmd.Annotations[ignoreGrounded] == "true"
}

func loadConfig(path string, explicit bool) (config.Config, error) {
	cfg, err := config.LoadFile(path)
	if errors.Is(err, fs.ErrNotExist) && !explicit {
		return config.Default(), nil
	}
	return cfg, err
}

func stub(use, short string) Factory {
	return func(*Deps) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, RunE: func(cmd *cobra.Command, _ []string) error {
			return withCode(ExitNotImplemented, fmt.Errorf("%s is not implemented yet", cmd.CommandPath()))
		}}
	}
}

func group(use, short string, children ...Factory) Factory {
	return func(d *Deps) *cobra.Command {
		g := &cobra.Command{Use: use, Short: short}
		for _, c := range children {
			g.AddCommand(c(d))
		}
		return g
	}
}

func exempt() map[string]string { return map[string]string{ignoreGrounded: "true"} }

func versionCmd(d *Deps) *cobra.Command {
	return &cobra.Command{Use: "version", Short: "Print the version", Annotations: exempt(),
		RunE: func(*cobra.Command, []string) error {
			_, err := fmt.Fprintln(d.Stdout, version.String())
			return err
		}}
}

func groundedCmd(d *Deps) *cobra.Command {
	var reason string
	c := &cobra.Command{Use: "grounded", Short: "Engage the kill switch: every command refuses to run", Annotations: exempt(),
		RunE: func(*cobra.Command, []string) error {
			at := d.Clock.Now()
			if err := (killswitch.Switch{Dir: d.StateDir}).Engage(reason, d.Actor, at); err != nil {
				return err
			}
			if err := record(d, at, "killswitch.engaged", map[string]any{"reason": reason, "state_dir": filepath.Clean(d.StateDir)}); err != nil {
				return err
			}
			_, err := fmt.Fprintln(d.Stdout, "Timmy is grounded. Nothing runs until `timmy ungrounded`.")
			return err
		}}
	c.Flags().StringVar(&reason, "reason", "", "why Timmy is grounded")
	return c
}

func ungroundedCmd(d *Deps) *cobra.Command {
	return &cobra.Command{Use: "ungrounded", Short: "Release the kill switch", Annotations: exempt(),
		RunE: func(*cobra.Command, []string) error {
			at := d.Clock.Now()
			if err := (killswitch.Switch{Dir: d.StateDir}).Release(); err != nil {
				return err
			}
			if err := record(d, at, "killswitch.released", nil); err != nil {
				return err
			}
			_, err := fmt.Fprintln(d.Stdout, "Fine. Timmy is out again.")
			return err
		}}
}

// record writes an audit event. Inputs here are always valid, so the only
// failure is the sink itself.
func record(d *Deps, at time.Time, kind string, payload map[string]any) error {
	e, _ := contracts.NewAuditEvent(at, kind, d.Actor, payload)
	return d.Audit.Audit(e)
}

// ExitCodeOf is the process exit code err maps to: ExitOK for nil, the code
// given with ExitWith or UsageError, and ExitError for any other error.
func ExitCodeOf(err error) int {
	if err == nil {
		return ExitOK
	}
	var ee *exitError
	if errors.As(err, &ee) {
		return ee.code
	}
	return ExitError
}
