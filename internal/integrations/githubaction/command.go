package githubaction

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/scan"
)

const (
	defaultAPIURL = "https://api.github.com"
	apiTimeout    = 30 * time.Second
	reportMD      = "report.md"
	reportSARIF   = "report.sarif"
)

func init() {
	cli.Register("action", func(d *cli.Deps) *cobra.Command { return command(d, osEnv()) })
}

// Env holds what the action reaches out to, so tests can substitute it. The
// zero value of every field means the production default.
type Env struct {
	Getenv   func(string) string // nil: os.Getenv
	ReadFile func(string) ([]byte, error)
	HTTP     *http.Client // nil: a client with a timeout
	// Scan runs the scan; nil: scan.Run, the same pipeline as `timmy scan`.
	Scan func(context.Context, scan.Inputs, scan.Options) (scan.Result, error)
}

func osEnv() Env { return Env{}.withDefaults() }

func (e Env) withDefaults() Env {
	if e.Getenv == nil {
		e.Getenv = os.Getenv
	}
	if e.ReadFile == nil {
		e.ReadFile = os.ReadFile
	}
	if e.HTTP == nil {
		e.HTTP = &http.Client{Timeout: apiTimeout}
	}
	if e.Scan == nil {
		e.Scan = scan.Run
	}
	return e
}

func apiURL(getenv func(string) string) string {
	if u := getenv("GITHUB_API_URL"); u != "" {
		return u
	}
	return defaultAPIURL
}

func workspace(getenv func(string) string) string {
	if w := getenv("GITHUB_WORKSPACE"); w != "" {
		return w
	}
	return "."
}

// command is `timmy action`. It takes no flags: everything comes from the
// environment the runner sets (see action.yml).
func command(d *cli.Deps, env Env) *cobra.Command {
	env = env.withDefaults()
	return &cobra.Command{
		Use:   "action",
		Short: "Run as a GitHub Action (reads INPUT_* and GITHUB_* variables)",
		Long: "Action scans the Terraform plan the workflow gives it, writes report.sarif and the step outputs,\n" +
			"and keeps one pull request comment up to date. It only reads: it never changes code, branches or checks.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd.Context(), d, env) },
	}
}

func run(ctx context.Context, d *cli.Deps, env Env) error {
	in, err := ParseInputs(env.Getenv)
	if err != nil {
		return cli.UsageError(err)
	}
	ws := workspace(env.Getenv)
	cfg := d.Config
	if in.Config != "" {
		if cfg, err = config.LoadFile(filepath.Join(ws, in.Config)); err != nil {
			return err
		}
	}
	opts := scan.Options{Attitude: in.Attitude, FailOn: in.FailOn, Formats: formatsFor(cfg, in)}
	for _, p := range in.PlanJSON {
		opts.Plans = append(opts.Plans, filepath.Join(ws, p))
	}
	res, err := env.Scan(ctx, scan.Inputs{Config: cfg, StateDir: stateDir(d, env.Getenv), Clock: d.Clock, Actor: d.Actor}, opts)
	var grounded *scan.GroundedError
	if errors.As(err, &grounded) {
		fmt.Fprintln(d.Stderr, grounded.Error())
		return cli.ExitWith(cli.ExitGrounded, err)
	}
	if err != nil {
		return err
	}
	mdPath, err := reportPath(res.Reports, reportMD)
	if err != nil {
		return err
	}
	markdown, err := env.ReadFile(mdPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", reportMD, err)
	}
	sarifFile := ""
	if in.SARIF {
		if sarifFile, err = reportPath(res.Reports, reportSARIF); err != nil {
			return err
		}
	}
	if err := shareReports(res.Reports); err != nil {
		fmt.Fprintf(d.Stdout, "::warning::Could not make the reports readable by the runner user: %s\n", oneLine(err.Error()))
	}
	fmt.Fprintf(d.Stdout, "Grade: %s (%d/100), %d findings\n", res.Grade, res.Score, res.Findings)
	if err := writeOutputs(env.Getenv("GITHUB_OUTPUT"), res, sarifFile); err != nil {
		return err
	}
	if in.Comment {
		if err := postComment(ctx, d, env, in, string(markdown)); err != nil {
			return err
		}
	}
	if res.Failing > 0 {
		return cli.ExitWith(cli.ExitFindings, fmt.Errorf("%d findings at or above %s", res.Failing, in.FailOn))
	}
	return nil
}

// formatsFor is the configured formats plus the ones the action needs.
// stateDir keeps Timmy's database out of the workspace (RUNNER_TEMP when the
// runner sets it), so the action leaves nothing behind in the checkout.
func stateDir(d *cli.Deps, getenv func(string) string) string {
	if tmp := getenv("RUNNER_TEMP"); tmp != "" {
		return filepath.Join(tmp, "timmy")
	}
	return d.StateDir
}

// shareReports makes the written reports and their directories readable by
// everyone. The container may run as another user than the runner, which must
// read report.sarif to upload it; scan writes reports 0600 in 0750 directories.
// The reports are meant to be shared: they go in a pull request comment.
func shareReports(paths []string) error {
	var errs []error
	for _, p := range paths {
		// The runner user must read these; they are shared in the pull request anyway.
		errs = append(errs, os.Chmod(p, 0o644), os.Chmod(filepath.Dir(p), 0o755)) //nolint:gosec // see above
	}
	return errors.Join(errs...)
}

func formatsFor(cfg config.Config, in Inputs) []string {
	out := slices.Clone(cfg.Outputs.Formats)
	need := []string{"md"}
	if in.SARIF {
		need = append(need, "sarif")
	}
	for _, f := range need {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// reportPath finds the written report named name.
func reportPath(written []string, name string) (string, error) {
	for _, p := range written {
		if filepath.Base(p) == name {
			return p, nil
		}
	}
	return "", fmt.Errorf("the scan wrote no %s (reports: %v)", name, written)
}

// writeOutputs appends the step outputs to the file $GITHUB_OUTPUT names.
func writeOutputs(path string, res scan.Result, sarifFile string) error {
	if path == "" {
		return nil
	}
	lines := []string{"grade=" + res.Grade, fmt.Sprintf("findings=%d", res.Findings)}
	if sarifFile != "" {
		lines = append(lines, "sarif-file="+sarifFile)
	}
	for _, l := range lines {
		if strings.ContainsAny(l, "\r\n") {
			return fmt.Errorf("refusing to write a multi-line value to GITHUB_OUTPUT: %q", l)
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("writing GITHUB_OUTPUT: %w", err)
	}
	_, err = io.WriteString(f, strings.Join(lines, "\n")+"\n")
	return errors.Join(err, f.Close())
}

// postComment upserts the pull request comment. Having no pull request is a
// notice; GitHub refusing the comment (a fork's read-only token) is a warning:
// neither fails the run, only a misconfiguration does.
func postComment(ctx context.Context, d *cli.Deps, env Env, in Inputs, markdown string) error {
	pr, ok, err := pullRequest(env)
	if err != nil {
		return err
	}
	if !ok {
		fmt.Fprintln(d.Stdout, "::notice::Not a pull request event: no comment posted.")
		return nil
	}
	repo := env.Getenv("GITHUB_REPOSITORY")
	switch {
	case in.Token == "":
		return errors.New("commenting needs the github-token input (or GITHUB_TOKEN); pass comment: false to skip it")
	case repo == "":
		return errors.New("commenting needs GITHUB_REPOSITORY, which the runner sets")
	}
	client := Client{BaseURL: apiURL(env.Getenv), Token: in.Token, HTTP: env.HTTP}
	url, created, err := client.Upsert(ctx, repo, pr, BuildComment(markdown))
	if err != nil {
		fmt.Fprintf(d.Stdout, "::warning::Could not post the pull request comment: %s\n", oneLine(err.Error()))
		return nil
	}
	verb := "Updated"
	if created {
		verb = "Posted"
	}
	fmt.Fprintf(d.Stdout, "%s the pull request comment: %s\n", verb, url)
	return nil
}

// pullRequest reads the pull request number from the event payload.
func pullRequest(env Env) (int, bool, error) {
	path := env.Getenv("GITHUB_EVENT_PATH")
	if path == "" {
		return 0, false, nil
	}
	raw, err := env.ReadFile(path)
	if err != nil {
		return 0, false, fmt.Errorf("reading the event payload: %w", err)
	}
	return PullRequestNumber(raw)
}

func oneLine(s string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(s) }
