package router

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"slices"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func init() { cli.Register("models", newModelsCmd) }

// Row is one model's standing for one job, over the router's window.
type Row struct {
	Model        string
	Runs         int
	Success      float64 // mean Outcome.Success
	Reward       float64 // mean Reward
	Belief       float64 // posterior mean the router actually uses
	AvgCostUSD   float64
	AvgLatencyMS float64
}

// JobBoard is the ranked rows for one job.
type JobBoard struct {
	Job  contracts.JobType
	Rows []Row
}

// Scoreboard summarises outcomes the way the router sees them: per (job,
// model), only the newest cfg.Window outcomes count. Jobs come in
// contracts.AllJobTypes order, models best belief first (ties by name).
func Scoreboard(outcomes []contracts.Outcome, cfg config.Router) []JobBoard {
	store := NewMemoryStore()
	var order []storeKey
	seen := map[storeKey]bool{}
	for _, o := range outcomes {
		_ = store.Record(o) // callers pass validated outcomes; invalid ones are skipped
		k := storeKey{o.Job, o.Model}
		if !seen[k] {
			seen[k] = true
			order = append(order, k)
		}
	}
	var boards []JobBoard
	for _, job := range contracts.AllJobTypes() {
		var rows []Row
		for _, k := range order {
			if k.job != job {
				continue
			}
			recent, _ := store.Recent(job, k.model, cfg.Window)
			rows = append(rows, rowOf(k.model, recent, cfg))
		}
		if len(rows) == 0 {
			continue
		}
		slices.SortFunc(rows, func(a, b Row) int {
			return cmp.Or(cmp.Compare(b.Belief, a.Belief), cmp.Compare(a.Model, b.Model))
		})
		boards = append(boards, JobBoard{Job: job, Rows: rows})
	}
	return boards
}

func rowOf(model string, recent []contracts.Outcome, cfg config.Router) Row {
	r := Row{Model: model, Runs: len(recent), Belief: posteriorOf(recent, cfg).Mean()}
	for _, o := range recent {
		r.Success += o.Success
		r.Reward += Reward(o, cfg)
		r.AvgCostUSD += o.CostUSD
		r.AvgLatencyMS += float64(o.LatencyMS)
	}
	n := float64(len(recent))
	r.Success /= n
	r.Reward /= n
	r.AvgCostUSD /= n
	r.AvgLatencyMS /= n
	return r
}

// writeScoreboard prints boards as aligned tables under a title. The text is
// built in memory so a write failure is reported once, at the end.
func writeScoreboard(w io.Writer, boards []JobBoard) error {
	var buf bytes.Buffer
	buf.WriteString("Timmy's favorite brains\n")
	if len(boards) == 0 {
		buf.WriteString("\nTimmy hasn't tried any brains yet.\n")
	}
	for _, b := range boards {
		fmt.Fprintf(&buf, "\n%s\n", b.Job)
		tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "MODEL\tRUNS\tSUCCESS\tREWARD\tBELIEF\tAVG_COST_USD\tAVG_LATENCY_MS")
		for _, r := range b.Rows {
			fmt.Fprintf(tw, "%s\t%d\t%.2f\t%.2f\t%.2f\t%.4f\t%.0f\n", r.Model, r.Runs, r.Success, r.Reward, r.Belief, r.AvgCostUSD, r.AvgLatencyMS)
		}
		_ = tw.Flush() // writes to a bytes.Buffer cannot fail
	}
	_, err := w.Write(buf.Bytes())
	return err
}

// newModelsCmd builds `timmy models`. Until M2 wires the database in,
// `models stats` reads outcomes from a JSONL file given with --outcomes
// (one contracts.Outcome per line, see LoadOutcomes).
func newModelsCmd(d *cli.Deps) *cobra.Command {
	models := &cobra.Command{Use: "models", Short: "Inspect the model router"}
	var path string
	stats := &cobra.Command{
		Use:   "stats",
		Short: "Show Timmy's favorite brains",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			outcomes, err := LoadOutcomesFile(path)
			if err != nil {
				return err
			}
			return writeScoreboard(d.Stdout, Scoreboard(outcomes, d.Config.LLM.Router))
		},
	}
	stats.Flags().StringVar(&path, "outcomes", "", "JSONL file of outcomes (stand-in for the database until M2)")
	_ = stats.MarkFlagRequired("outcomes")
	models.AddCommand(stats)
	return models
}
