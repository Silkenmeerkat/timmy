package scan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"

	"github.com/Silkenmeerkat/timmy/internal/checks/engine"
	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/internal/render"
	"github.com/Silkenmeerkat/timmy/internal/render/formats"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

const (
	defaultStorageURL = "sqlite://.timmy/timmy.db"
	maxAttitude       = 3
)

// Inputs are the things every scan or report needs, supplied by the caller.
type Inputs struct {
	Config   config.Config
	StateDir string
	Clock    contracts.Clock
	Actor    string
	Env      Env
}

// Options are the flags of `timmy scan`.
type Options struct {
	Only       []string // scouts to run regardless of config
	Plans      []string // Terraform plan or state files to scan (enables terraform)
	Attitude   *int     // overrides the configured attitude
	Formats    []string // overrides outputs.formats
	DefaultEnv string   // environment of Terraform resources that name none
	FailOn     string   // severity at which findings count as failing
}

// ReportOptions are the flags of `timmy report`.
type ReportOptions struct {
	Attitude *int
	Formats  []string
}

// Result summarises one scan or report.
type Result struct {
	ScanID        int64
	Scouts        []string // scouts that completed
	Warnings      []string
	CheckErrors   []string
	Facts         int
	Findings      int
	BySeverity    map[contracts.Severity]int
	Grade         string
	Score         int
	Delta         memory.Delta
	DraftsWritten int
	DraftsRefused int
	DraftsSkipped int
	Failing       int // findings at or above Options.FailOn
	Reports       []string
}

// GroundedError is returned when the kill switch is engaged.
type GroundedError struct{ State killswitch.State }

func (e *GroundedError) Error() string { return e.State.Message() }

// storageURL is the memory database: the configured URL, except that the
// default one follows a non-default state directory.
func storageURL(cfg config.Config, stateDir string) string {
	if cfg.Storage.URL == defaultStorageURL && stateDir != ".timmy" {
		return "sqlite://" + stateDir + "/timmy.db"
	}
	return cfg.Storage.URL
}

// withDefaults fills the production collaborators the caller left out.
func (e Env) withDefaults() Env {
	if e.Getenv == nil {
		e.Getenv = os.Getenv
	}
	if e.Scouts == nil {
		e.Scouts = scout.Lookup
	}
	if e.ScoutNames == nil {
		e.ScoutNames = scout.Names
	}
	if e.Checks == nil {
		e.Checks = check.All
	}
	return e
}

// override applies attitude and format flags to cfg and validates them.
func override(cfg config.Config, attitude *int, fmts []string) (config.Config, error) {
	if attitude != nil {
		if *attitude < 0 || *attitude > maxAttitude {
			return cfg, cli.UsageError(fmt.Errorf("attitude must be 0-%d, got %d", maxAttitude, *attitude))
		}
		cfg.Attitude = *attitude
	}
	if len(fmts) > 0 {
		cfg.Outputs.Formats = fmts
	}
	if _, err := formats.Select(cfg.Outputs.Formats); err != nil {
		return cfg, cli.UsageError(err)
	}
	return cfg, nil
}

// Run performs one scan: collect, check, record, tell, draft and render.
//
// It refuses to start when grounded, records nothing until the scouts have
// finished, and never executes anything: drafts are files, and only the
// Referee lets one be written.
func Run(ctx context.Context, in Inputs, opts Options) (Result, error) {
	env := in.Env.withDefaults()
	cfg, err := override(in.Config, opts.Attitude, opts.Formats)
	if err != nil {
		return Result{}, err
	}
	var failOn contracts.Severity
	if opts.FailOn != "" {
		if failOn, err = contracts.ParseSeverity(opts.FailOn); err != nil {
			return Result{}, cli.UsageError(err)
		}
	}
	cfg, names, err := selectScouts(cfg, opts.Only, opts.Plans, env.ScoutNames())
	if err != nil {
		return Result{}, err
	}
	checks, err := registeredChecks(env, in.Clock)
	if err != nil {
		return Result{}, err
	}
	if st := (killswitch.Switch{Dir: in.StateDir}).Status(); st.Grounded {
		return Result{}, &GroundedError{State: st}
	}

	store, err := memory.Open(ctx, storageURL(cfg, in.StateDir), in.Clock)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = store.Close() }()
	a := auditor{sink: store, clock: in.Clock, actor: in.Actor}

	got, err := collect(ctx, cfg, names, env.Scouts, scout.Env{Clock: in.Clock, Audit: store})
	if err != nil {
		return Result{}, err
	}
	facts := resolveEnvironments(got.facts, opts.DefaultEnv)
	ix := contracts.NewFactIndex(facts...)
	findings, checkErrs := engine.Run(ctx, ix, cfg, checks)
	res := Result{Warnings: got.warnings, Facts: len(facts), Findings: len(findings)}
	for _, p := range got.ran {
		res.Scouts = append(res.Scouts, string(p))
	}
	for _, ce := range checkErrs {
		res.CheckErrors = append(res.CheckErrors, ce.Error())
	}

	if env.Skills == nil && cfg.LLM.Enabled && len(cfg.LLM.Models) > 0 {
		loader, closeSkills, err := openSkills(cfg)
		if err != nil {
			return res, err
		}
		defer closeSkills()
		env.Skills = loader
	}
	b := &brain{cfg: cfg, stateDir: in.StateDir, clock: in.Clock, env: env, store: store, sink: store}
	d := &drafter{cfg: cfg, stateDir: in.StateDir, actor: in.Actor, clock: in.Clock, sink: store}
	var batch contracts.StoryBatch
	var made drafted
	steps := []func() error{
		func() (err error) { res.ScanID, err = store.StartScan(ctx); return },
		func() error { return store.RecordFacts(ctx, res.ScanID, facts) },
		func() (err error) {
			res.Delta, err = store.RecordFindings(ctx, res.ScanID, findings, got.ran...)
			return
		},
		func() error { return saveCheckErrors(ctx, store, res.ScanID, res.CheckErrors) },
		func() (err error) {
			var warns []string
			batch, warns, err = b.stories(ctx, findings, ix)
			res.Warnings = append(res.Warnings, warns...)
			return
		},
		func() error { return store.RecordStories(ctx, res.ScanID, batch.Stories) },
		func() (err error) { made, err = d.draft(ctx, findings, ix); return },
		func() error { return store.RecordDrafts(ctx, res.ScanID, made.drafts) },
		func() error {
			return a.record("scan.completed", map[string]any{
				"scan_id": res.ScanID, "scouts": res.Scouts, "facts": len(facts), "findings": findingIDs(findings),
				"drafts": len(made.drafts), "refused": made.refused, "skipped": made.skipped,
			})
		},
		func() error { return present(ctx, store, cfg, &res) },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return res, err
		}
	}
	res.DraftsWritten, res.DraftsRefused, res.DraftsSkipped = len(made.drafts), made.refused, made.skipped
	for _, f := range findings {
		if failOn != "" && f.Severity.Rank() >= failOn.Rank() {
			res.Failing++
		}
	}
	return res, nil
}

// findingIDs lists the ids of findings, sorted.
func findingIDs(findings []contracts.Finding) []string {
	ids := make([]string, len(findings))
	for i, f := range findings {
		ids[i] = f.ID
	}
	slices.Sort(ids)
	return ids
}

// Rerender writes the reports of the latest scan again from memory, without
// scanning: `timmy report`.
func Rerender(ctx context.Context, in Inputs, opts ReportOptions) (Result, error) {
	env := in.Env.withDefaults()
	cfg, err := override(in.Config, opts.Attitude, opts.Formats)
	if err != nil {
		return Result{}, err
	}
	if _, err := registeredChecks(env, in.Clock); err != nil {
		return Result{}, err
	}
	store, err := memory.Open(ctx, storageURL(cfg, in.StateDir), in.Clock)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = store.Close() }()
	var res Result
	return res, present(ctx, store, cfg, &res)
}

// registeredChecks returns the checks bound to the scan clock. Renderers look
// checks up by id too, so having none registered means the binary is wrong.
func registeredChecks(env Env, clock contracts.Clock) ([]check.Check, error) {
	checks := env.Checks()
	if len(checks) == 0 {
		return nil, errors.New("no checks are registered: the binary was built without its check packs")
	}
	return check.BindClock(checks, clock), nil
}

// present rebuilds the report of the latest scan from memory and renders it,
// the same way for `scan` and `report`, filling the summary in res.
func present(ctx context.Context, store *memory.Store, cfg config.Config, res *Result) error {
	report, err := loadReport(ctx, store, cfg, cfg.Attitude)
	if err != nil {
		return err
	}
	rs, _ := formats.Select(cfg.Outputs.Formats) // validated by override
	if res.Reports, err = formats.WriteAll(cfg.Outputs.OutDir, report, rs); err != nil {
		return fmt.Errorf("writing reports to out_dir %s: %w", cfg.Outputs.OutDir, err)
	}
	summarize(report, res)
	return nil
}

// summarize fills the parts of res that follow from the report alone.
func summarize(r render.Report, res *Result) {
	res.Facts, res.Findings = r.FactCount, len(r.Findings)
	res.BySeverity = map[contracts.Severity]int{}
	for _, f := range r.Findings {
		res.BySeverity[f.Severity]++
	}
	res.Grade, res.Score = formats.Grade(r.Findings)
	res.CheckErrors = r.CheckErrors
	res.ScanID, _ = strconv.ParseInt(r.ScanID, 10, 64) // loadReport formats it from an int64
}

// auditor writes the scan's own audit events.
type auditor struct {
	sink interface {
		Audit(contracts.AuditEvent) error
	}
	clock contracts.Clock
	actor string
}

func (a auditor) record(kind string, payload map[string]any) error {
	ev, _ := contracts.NewAuditEvent(a.clock.Now(), kind, a.actor, payload) // the sink rejects an invalid event
	return a.sink.Audit(ev)
}
