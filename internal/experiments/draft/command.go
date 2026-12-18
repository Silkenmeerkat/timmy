package draft

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/internal/experiments/renderers"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/internal/referee"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	experimentsDir = "experiments" // under outputs.out_dir
	dirMode        = 0o750
	fileMode       = 0o600
)

func init() { cli.Register("draft", Command) }

// Command is `timmy draft <finding-id>`: it writes a rendered experiment draft
// and its ExperimentRequest to <out_dir>/experiments/. It never executes
// anything. Until `timmy scan` exists (M2), findings and facts come from JSON
// files given with --findings and --facts.
func Command(d *cli.Deps) *cobra.Command {
	var findingsPath, factsPath, engine string
	cmd := &cobra.Command{
		Use:   "draft <finding-id>",
		Short: "Draft an experiment for a finding (level 1); nothing is executed",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return run(cmd.Context(), d, args[0], findingsPath, factsPath, engine)
		},
	}
	cmd.Flags().StringVar(&findingsPath, "findings", "", "JSON file containing an array of findings")
	cmd.Flags().StringVar(&factsPath, "facts", "", "JSON file containing an array of facts")
	cmd.Flags().StringVar(&engine, "engine", "", "override the action's engine (e.g. litmus), if the catalog allows it")
	_ = cmd.MarkFlagRequired("findings")
	_ = cmd.MarkFlagRequired("facts")
	return cmd
}

func run(ctx context.Context, d *cli.Deps, findingID, findingsPath, factsPath, engine string) error {
	if d.Config.Level < contracts.LevelDare {
		return fmt.Errorf("drafting experiments needs level 1 (dare); this config is level %d (%s). Set level: 1 in timmy.yaml",
			int(d.Config.Level), d.Config.Level)
	}
	findings, err := readJSON[[]contracts.Finding](findingsPath)
	if err != nil {
		return err
	}
	finding, err := pick(findings, findingID, findingsPath)
	if err != nil {
		return err
	}
	facts, err := readJSON[[]contracts.Fact](factsPath)
	if err != nil {
		return err
	}
	req, err := For(finding, contracts.NewFactIndex(facts...), d.Config)
	if err != nil {
		return err
	}
	if engine != "" {
		req.Engine = contracts.Engine(engine)
	}
	rendered, err := renderers.Render(experiments.Default(), req)
	if err != nil {
		return err
	}
	decision, err := referee.Evaluate(ctx, req, d.Config, referee.Context{
		KillSwitch: (killswitch.Switch{Dir: d.StateDir}).Status(),
		Catalog:    catalogSet(),
		Now:        d.Clock.Now(),
		Audit:      d.Audit,
	})
	if err != nil {
		return fmt.Errorf("the Referee could not decide, so no draft was written: %w", err)
	}
	if !decision.Allowed {
		return fmt.Errorf("the Referee denied this draft: %s", strings.Join(failures(decision.Reasons), "; "))
	}
	dir := filepath.Join(d.Config.Outputs.OutDir, experimentsDir)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	reqJSON, _ := json.MarshalIndent(req, "", "  ") // plain data cannot fail to marshal
	draftPath := filepath.Join(dir, rendered.Filename)
	requestPath := filepath.Join(dir, req.FindingID+"-"+strings.ReplaceAll(req.Action, ".", "-")+".request.json")
	for _, w := range []struct{ path, content string }{{draftPath, rendered.Rendered}, {requestPath, string(reqJSON) + "\n"}} {
		if err := os.WriteFile(w.path, []byte(w.content), fileMode); err != nil {
			return fmt.Errorf("writing %s: %w", w.path, err)
		}
	}
	ev, _ := contracts.NewAuditEvent(d.Clock.Now(), "experiment.drafted", d.Actor, map[string]any{
		"finding_id": finding.ID, "request_id": req.ID, "action": req.Action, "engine": string(req.Engine), "file": rendered.Filename,
	})
	if err := d.Audit.Audit(ev); err != nil {
		return err
	}
	_, err = fmt.Fprintf(d.Stdout, "Drafted %s\nDraft only: nothing was executed. Replace every REPLACE_ME placeholder and have the Referee approve it first.\n", draftPath)
	return err
}

func pick(findings []contracts.Finding, id, path string) (contracts.Finding, error) {
	have := make([]string, len(findings))
	for i, f := range findings {
		if f.ID == id {
			return f, nil
		}
		have[i] = f.ID
	}
	list := "none"
	if len(have) > 0 {
		list = strings.Join(have, ", ")
	}
	return contracts.Finding{}, cli.UsageError(fmt.Errorf("finding '%s' not found in %s (have: %s)", id, path, list))
}

func readJSON[T any](path string) (T, error) {
	var v T
	b, err := os.ReadFile(path)
	if err != nil {
		return v, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return v, fmt.Errorf("parsing %s: %w", path, err)
	}
	return v, nil
}

// catalogSet is the catalog's action ids in the shape the Referee wants.
func catalogSet() map[string]struct{} {
	set := map[string]struct{}{}
	for _, id := range experiments.Default().IDs() {
		set[id] = struct{}{}
	}
	return set
}

// failures keeps the reasons for rules that failed.
func failures(reasons []string) []string {
	var out []string
	for _, r := range reasons {
		if strings.HasPrefix(r, "FAIL ") || strings.HasPrefix(r, "DENY ") {
			out = append(out, r)
		}
	}
	return out
}
