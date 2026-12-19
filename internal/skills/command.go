package skills

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
	skillsfs "github.com/Silkenmeerkat/timmy/skills"
)

// File names, inside the state directory, of the eval records.
const (
	// EvalsFile is the qualification records file (in the state directory) that the router reads.
	EvalsFile     = "skill-evals.jsonl"
	baselinesFile = "skill-baselines.jsonl" // no-skill baselines, never used for qualification
)

func init() {
	cli.Register("skills", func(d *cli.Deps) *cobra.Command {
		return newSkillsCmd(d, cmdEnv{Embedded: skillsfs.FS})
	})
}

// cmdEnv holds what the commands need besides Deps.
type cmdEnv struct {
	Embedded fs.FS
}

var providerFactory func(config.Config) (Provider, error)

// SetProviderFactory wires the LLM provider layer into `timmy skills eval`.
// Without it only --replay runs are possible.
func SetProviderFactory(f func(config.Config) (Provider, error)) { providerFactory = f }

func newSkillsCmd(d *cli.Deps, env cmdEnv) *cobra.Command {
	root := &cobra.Command{Use: "skills", Short: "Lint and evaluate Agent Skills"}
	root.AddCommand(lintCmd(d, env), evalCmd(d, env, ModeSkill), evalCmd(d, env, ModeBaseline))
	return root
}

// openLoader builds a loader over the embedded skills, the configured
// directories (missing ones are skipped) and extra directories (which must
// exist). The returned function closes the directories.
func openLoader(d *cli.Deps, env cmdEnv, extra []string) (*FSLoader, func(), error) {
	var paths []string
	for _, p := range d.Config.Skills.Paths {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			paths = append(paths, p)
		}
	}
	dirs, err := OpenDirs(append(paths, extra...))
	if err != nil {
		return nil, nil, err
	}
	sources := []Source{{Label: "embedded", FS: env.Embedded}}
	for _, s := range dirs {
		sources = append(sources, s.Source)
	}
	return NewLoader(sources...), func() { CloseAll(dirs) }, nil
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func lintCmd(d *cli.Deps, env cmdEnv) *cobra.Command {
	var extra []string
	c := &cobra.Command{
		Use:   "lint",
		Short: "Check every skill against the Agent Skills authoring rules",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			l, closeDirs, err := openLoader(d, env, extra)
			if err != nil {
				return err
			}
			defer closeDirs()
			issues := l.Lint()
			errCount := 0
			for _, i := range issues {
				fmt.Fprintln(d.Stdout, i)
				if i.Severity == SeverityError {
					errCount++
				}
			}
			if len(issues) == 0 {
				fmt.Fprintf(d.Stdout, "skills lint: ok: %s\n", plural(len(l.skillDirs()), "skill"))
				return nil
			}
			fmt.Fprintf(d.Stdout, "skills lint: %s, %s\n", plural(errCount, "error"), plural(len(issues)-errCount, "warning"))
			if errCount > 0 {
				return fmt.Errorf("lint failed: %s", plural(errCount, "error"))
			}
			return nil
		},
	}
	c.Flags().StringArrayVar(&extra, "path", nil, "extra directory of skills to lint (repeatable)")
	return c
}

func evalCmd(d *cli.Deps, env cmdEnv, mode Mode) *cobra.Command {
	var models []string
	var replay, results, baselines string
	use, short := "eval <name>", "Run a skill's evals against models and record the pass rates"
	if mode == ModeBaseline {
		use, short = "baseline <name>", "Run a skill's evals with the skill withheld, for comparison"
	}
	c := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			skill := args[0]
			if results == "" {
				results = filepath.Join(d.StateDir, EvalsFile)
			}
			if baselines == "" {
				baselines = filepath.Join(d.StateDir, baselinesFile)
			}
			l, closeDirs, err := openLoader(d, env, nil)
			if err != nil {
				return err
			}
			defer closeDirs()
			p, err := pickProvider(d, replay)
			if err != nil {
				return err
			}
			got, err := Harness{Loader: l, Provider: p}.Run(cmd.Context(), skill, models, mode)
			if err != nil {
				return err
			}
			printResults(d, got)
			target := results
			if mode == ModeBaseline {
				target = baselines
			}
			return record(d, l, skill, got, target, results, baselines)
		},
	}
	c.Flags().StringSliceVar(&models, "models", nil, "comma-separated models to evaluate, as named in the config")
	c.Flags().StringVar(&replay, "replay", "", "JSON file of scenario id to output text, used instead of calling a model")
	c.Flags().StringVar(&results, "results", "", "qualification records file the router reads (default <state-dir>/"+EvalsFile+")")
	c.Flags().StringVar(&baselines, "baseline-results", "", "baseline records file (default <state-dir>/"+baselinesFile+")")
	return c
}

func pickProvider(d *cli.Deps, replay string) (Provider, error) {
	if replay != "" {
		data, err := os.ReadFile(replay)
		if err != nil {
			return nil, err
		}
		return ParseReplay(data)
	}
	if providerFactory == nil {
		return nil, errors.New("no LLM provider is wired in; pass --replay <file> to evaluate recorded outputs offline")
	}
	return providerFactory(d.Config)
}

func printResults(d *cli.Deps, results []ModelResult) {
	for _, r := range results {
		fmt.Fprintf(d.Stdout, "%s: %d/%d (%.0f%%)\n", r.Model, r.Passed, r.Total, 100*r.PassRate())
		for _, s := range r.Scenarios {
			for _, f := range s.Failures {
				fmt.Fprintf(d.Stdout, "  %s: %s\n", s.ID, f)
			}
		}
	}
}

// record saves the records for the run and regenerates EVAL_RESULTS.md.
func record(d *cli.Deps, l *FSLoader, skill string, got []ModelResult, target, results, baselines string) error {
	recs := QualRecords(skill, got)
	if len(recs) == 0 {
		fmt.Fprintf(d.Stdout, "skill %q serves no job, so nothing is recorded for the router and no EVAL_RESULTS.md is written\n", skill)
		return nil
	}
	_ = os.MkdirAll(d.StateDir, 0o750) // a failure surfaces when the file is opened
	if err := AppendRecords(target, recs); err != nil {
		return err
	}
	withSkill, err := ReadRecords(results, skill)
	if err != nil {
		return err
	}
	baseline, err := ReadRecords(baselines, skill)
	if err != nil {
		return err
	}
	if err := l.WriteResults(skill, RenderResults(skill, withSkill, baseline)); err != nil {
		return fmt.Errorf("%w (the records were saved to %s)", err, target)
	}
	return nil
}
