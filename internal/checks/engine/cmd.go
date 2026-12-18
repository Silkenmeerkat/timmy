package engine

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/pkg/check"
)

func init() {
	cli.Register("checks", func(d *cli.Deps) *cobra.Command { return newChecksCmd(d, check.All) })
}

// formats lists the accepted --format values, in help order.
const formats = "table, md, json"

// row is one line of `checks list` output.
type row struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Provider string `json:"provider"`
}

func newChecksCmd(d *cli.Deps, all func() []check.Check) *cobra.Command {
	root := &cobra.Command{Use: "checks", Short: "Inspect checks"}
	var format string
	list := &cobra.Command{
		Use:   "list",
		Short: "List every check",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			rows := []row{}
			for _, c := range all() {
				m := c.Meta()
				rows = append(rows, row{m.ID, string(m.DefaultSeverity), m.Title, m.Provider})
			}
			return write(d.Stdout, format, rows)
		},
	}
	list.Flags().StringVar(&format, "format", "table", "output format: "+formats)
	root.AddCommand(list)
	return root
}

func write(w io.Writer, format string, rows []row) error {
	if format == "table" {
		return writeTable(w, rows)
	}
	if format == "md" {
		return writeMarkdown(w, rows)
	}
	if format == "json" {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	}
	return cli.UsageError(fmt.Errorf("unknown format %q (want %s)", format, formats))
}

func writeTable(w io.Writer, rows []row) error {
	const pad = 2
	tw := tabwriter.NewWriter(w, 0, 0, pad, ' ', 0)
	fmt.Fprintln(tw, "ID\tSEVERITY\tTITLE\tPROVIDER")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.ID, r.Severity, r.Title, r.Provider)
	}
	return tw.Flush()
}

func writeMarkdown(w io.Writer, rows []row) error {
	var b strings.Builder
	b.WriteString("| ID | Severity | Title | Provider |\n|---|---|---|---|\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", r.ID, r.Severity, mdEscape(r.Title), mdEscape(r.Provider))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func mdEscape(s string) string { return strings.ReplaceAll(s, "|", `\|`) }
