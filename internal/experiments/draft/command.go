package draft

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/internal/experiments/renderers"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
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
	decision, err := Decide(ctx, req, d.Config, d.StateDir, d.Clock.Now(), d.Audit)
	if err != nil {
		return fmt.Errorf("the Referee could not decide, so no draft was written: %w", err)
	}
	if !decision.Allowed {
		return fmt.Errorf("the Referee denied this draft: %s", strings.Join(Failures(decision.Reasons), "; "))
	}
	draftPath, err := Write(d.Audit, d.Actor, d.Clock.Now(), d.Config.Outputs.OutDir, rendered)
	if err != nil {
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
