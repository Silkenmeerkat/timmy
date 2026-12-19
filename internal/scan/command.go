package scan

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// envFixtures names a directory of recorded model answers for the fake LLM.
const envFixtures = "TIMMY_LLM_FIXTURES"

func init() {
	cli.Register("scan", func(d *cli.Deps) *cobra.Command { return scanCommand(d, osEnv()) })
	cli.Register("report", func(d *cli.Deps) *cobra.Command { return reportCommand(d, osEnv()) })
}

// osEnv is the production environment: the process environment, and recorded
// model answers from $TIMMY_LLM_FIXTURES when set.
func osEnv() Env {
	env := Env{Getenv: os.Getenv}
	if dir := os.Getenv(envFixtures); dir != "" {
		env.Fixtures = os.DirFS(dir)
	}
	return env
}

func inputs(d *cli.Deps, env Env) Inputs {
	return Inputs{Config: d.Config, StateDir: d.StateDir, Clock: d.Clock, Actor: d.Actor, Env: env}
}

// scanCommand is `timmy scan`.
func scanCommand(d *cli.Deps, env Env) *cobra.Command {
	var opts Options
	var attitude int
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Snoop on your infrastructure and tattle",
		Long: "Scan runs the enabled scouts, checks what they found, ranks the findings and writes the report.\n" +
			"It only reads: nothing in your cloud or cluster is ever changed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("attitude") {
				opts.Attitude = &attitude
			}
			res, err := Run(cmd.Context(), inputs(d, env), opts)
			var grounded *GroundedError
			if errors.As(err, &grounded) {
				fmt.Fprintln(d.Stderr, grounded.Error())
				return cli.ExitWith(cli.ExitGrounded, err)
			}
			if err != nil {
				return err
			}
			printSummary(d.Stdout, d.Stderr, d.Config.Level, res)
			if res.Failing > 0 {
				return cli.ExitWith(cli.ExitFindings, fmt.Errorf("%s at or above %s", count(res.Failing, "finding"), opts.FailOn))
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringSliceVar(&opts.Only, "only", nil, "run only these scouts (aws,k8s,terraform), enabled or not")
	f.StringArrayVar(&opts.Plans, "plan", nil, "Terraform plan or state file to scan (repeatable)")
	f.IntVar(&attitude, "attitude", 0, "attitude 0-3 (report card, smirk, brat, tantrum); overrides the config")
	f.StringSliceVar(&opts.Formats, "format", nil, "report formats (md,html,json,sarif); overrides the config")
	f.StringVar(&opts.DefaultEnv, "default-env", "", "environment of Terraform resources that name none")
	f.StringVar(&opts.FailOn, "fail-on", "", "exit with code 5 if a finding is at or above this severity (low, medium, high, critical)")
	return cmd
}

// reportCommand is `timmy report`.
func reportCommand(d *cli.Deps, env Env) *cobra.Command {
	var opts ReportOptions
	var attitude int
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Re-render the last scan without rescanning",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("attitude") {
				opts.Attitude = &attitude
			}
			res, err := Rerender(cmd.Context(), inputs(d, env), opts)
			if err != nil {
				return err
			}
			fmt.Fprintf(d.Stdout, "Scan %d: %s, %s (%s)\n", res.ScanID, count(res.Facts, "fact"), count(res.Findings, "finding"), severities(res.BySeverity))
			printGradeAndReports(d.Stdout, res)
			return nil
		},
	}
	f := cmd.Flags()
	f.IntVar(&attitude, "attitude", 0, "attitude 0-3; overrides the config")
	f.StringSliceVar(&opts.Formats, "format", nil, "report formats (md,html,json,sarif); overrides the config")
	return cmd
}

func printSummary(stdout, stderr io.Writer, level contracts.Level, res Result) {
	for _, w := range res.Warnings {
		fmt.Fprintf(stderr, "warning: %s\n", w)
	}
	for _, e := range res.CheckErrors {
		fmt.Fprintf(stderr, "check error: %s\n", e)
	}
	fmt.Fprintf(stdout, "Scanned %s: %s, %s (%s)\n", strings.Join(res.Scouts, ", "), count(res.Facts, "fact"), count(res.Findings, "finding"), severities(res.BySeverity))
	fmt.Fprintf(stdout, "Since last time: %d new, %d seen again, %d fixed\n", len(res.Delta.New), len(res.Delta.Recurring), len(res.Delta.Fixed))
	if level >= contracts.LevelDare {
		fmt.Fprintf(stdout, "Drafts: %d written, %d refused by the Referee, %d skipped\n", res.DraftsWritten, res.DraftsRefused, res.DraftsSkipped)
	}
	printGradeAndReports(stdout, res)
}

func printGradeAndReports(w io.Writer, res Result) {
	fmt.Fprintf(w, "Grade: %s (%d/100)\n", res.Grade, res.Score)
	for _, p := range res.Reports {
		fmt.Fprintf(w, "Report: %s\n", p)
	}
}

// count formats "1 finding" / "2 findings".
func count(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// severities formats "critical 1, high 2" most severe first, or "none".
func severities(by map[contracts.Severity]int) string {
	var parts []string
	for _, s := range slices.Backward([]contracts.Severity{contracts.SeverityLow, contracts.SeverityMedium, contracts.SeverityHigh, contracts.SeverityCritical}) {
		if n := by[s]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", s, n))
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}
