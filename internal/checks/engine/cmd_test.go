package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func list(cs ...check.Check) func() []check.Check { return func() []check.Check { return cs } }

func runList(t *testing.T, l func() []check.Check, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := newChecksCmd(&cli.Deps{Stdout: &out}, l)
	cmd.SetArgs(append([]string{"list"}, args...))
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	err := cmd.Execute()
	return out.String(), err
}

func sample() []check.Check {
	return []check.Check{
		firing(meta("aws.rds.backup", "Backups too short", contracts.SeverityHigh)),
		firing(meta("k8s.pdb", "No PDB | none", contracts.SeverityLow)),
	}
}

func TestChecksListTable(t *testing.T) {
	got, err := runList(t, list(sample()...))
	if err != nil {
		t.Fatal(err)
	}
	want := "ID              SEVERITY  TITLE              PROVIDER\n" +
		"aws.rds.backup  high      Backups too short  aws\n" +
		"k8s.pdb         low       No PDB | none      aws\n"
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("(-want +got):\n%s", diff)
	}
}

func TestChecksListIsTableByDefaultAndExplicit(t *testing.T) {
	a, _ := runList(t, list(sample()...))
	b, _ := runList(t, list(sample()...), "--format", "table")
	if a != b {
		t.Fatalf("default and --format table differ:\n%s\n%s", a, b)
	}
}

func TestChecksListMarkdown(t *testing.T) {
	got, err := runList(t, list(sample()...), "--format", "md")
	if err != nil {
		t.Fatal(err)
	}
	want := "| ID | Severity | Title | Provider |\n" +
		"|---|---|---|---|\n" +
		"| `aws.rds.backup` | high | Backups too short | aws |\n" +
		"| `k8s.pdb` | low | No PDB \\| none | aws |\n"
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("(-want +got):\n%s", diff)
	}
}

func TestChecksListJSON(t *testing.T) {
	got, err := runList(t, list(sample()...), "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]string
	if err := json.Unmarshal([]byte(got), &rows); err != nil {
		t.Fatalf("invalid json %q: %v", got, err)
	}
	want := []map[string]string{
		{"id": "aws.rds.backup", "severity": "high", "title": "Backups too short", "provider": "aws"},
		{"id": "k8s.pdb", "severity": "low", "title": "No PDB | none", "provider": "aws"},
	}
	if diff := cmp.Diff(want, rows); diff != "" {
		t.Fatalf("(-want +got):\n%s", diff)
	}
	if !strings.HasSuffix(got, "\n") {
		t.Fatal("json output must end with a newline")
	}
}

func TestChecksListEmpty(t *testing.T) {
	for format, want := range map[string]string{
		"table": "ID  SEVERITY  TITLE  PROVIDER\n",
		"md":    "| ID | Severity | Title | Provider |\n|---|---|---|---|\n",
		"json":  "[]\n",
	} {
		got, err := runList(t, list(), "--format", format)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", format, got, want)
		}
	}
}

func TestChecksListRejectsUnknownFormat(t *testing.T) {
	_, err := runList(t, list(), "--format", "yaml")
	if err == nil || !strings.Contains(err.Error(), `"yaml"`) || !strings.Contains(err.Error(), "table, md, json") {
		t.Fatalf("err = %v", err)
	}
}

func TestChecksListUsesRegistryByDefault(t *testing.T) {
	check.Register(firing(meta("engine.cmd.test", "Registered", contracts.SeverityLow)))
	var out bytes.Buffer
	cmd := newChecksCmd(&cli.Deps{Stdout: &out}, check.All)
	cmd.SetArgs([]string{"list", "--format", "json"})
	if err := cmd.Execute(); err != nil || !strings.Contains(out.String(), "engine.cmd.test") {
		t.Fatalf("err=%v out=%q", err, out.String())
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestChecksListSurfacesWriteErrors(t *testing.T) {
	for _, format := range []string{"table", "md", "json"} {
		cmd := newChecksCmd(&cli.Deps{Stdout: failWriter{}}, list(sample()...))
		cmd.SetArgs([]string{"list", "--format", format})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "disk full") {
			t.Errorf("%s: err = %v", format, err)
		}
	}
}

func TestChecksListTakesNoArguments(t *testing.T) {
	if _, err := runList(t, list(), "extra"); err == nil {
		t.Fatal("positional arguments must be rejected")
	}
}
