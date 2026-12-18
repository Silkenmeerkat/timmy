// Package newcheck scaffolds a Timmy check and its test (docs/PLAN.md §6,
// the authoring-timmy-checks skill). The generated test is red until the
// check is implemented, which is where test-driven development starts.
package newcheck

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"unicode"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Spec describes the check to scaffold.
type Spec struct {
	ID       string // "aws.rds.backup_retention"
	Title    string // defaults to the id words
	Kind     string // resource kind the check looks at
	FactKey  string // fact the check reads
	Severity string // default severity
	Package  string // Go package name, defaults to <provider>checks
}

var (
	idRE      = regexp.MustCompile(`^[a-z0-9_]+(\.[a-z0-9_]+)+$`)
	packageRE = regexp.MustCompile(`^[a-z][a-z0-9]*$`)
	providers = map[string]string{"aws": "ProviderAWS", "k8s": "ProviderK8s", "terraform": "ProviderTerraform"}
)

// Validate reports the first problem with the spec.
func (s Spec) Validate() error {
	if !idRE.MatchString(s.ID) {
		return fmt.Errorf("--id %q must look like provider.name (lowercase letters, digits and underscores, for example aws.rds.backup_retention)", s.ID)
	}
	if _, ok := providers[s.provider()]; !ok {
		return fmt.Errorf("--id %q: provider %q must be aws, k8s or terraform", s.ID, s.provider())
	}
	if s.Kind == "" {
		return errors.New("--kind is required (the resource kind the check inspects, for example rds.db_instance)")
	}
	if s.FactKey == "" {
		return errors.New("--fact is required (the fact key the check reads, for example backup.retention_days)")
	}
	if _, err := contracts.ParseSeverity(s.Severity); err != nil {
		return fmt.Errorf("--severity: %w", err)
	}
	if !packageRE.MatchString(s.pkg()) {
		return fmt.Errorf("--package %q must be a lowercase Go package name", s.Package)
	}
	return nil
}

func (s Spec) provider() string { first, _, _ := strings.Cut(s.ID, "."); return first }

// words returns the id after the provider, split on dots and underscores.
func (s Spec) words() []string {
	_, rest, _ := strings.Cut(s.ID, ".")
	return strings.FieldsFunc(rest, func(r rune) bool { return r == '.' || r == '_' })
}

func (s Spec) pkg() string {
	if s.Package != "" {
		return s.Package
	}
	return s.provider() + "checks"
}

func (s Spec) title() string {
	if s.Title != "" {
		return s.Title
	}
	text := strings.Join(s.words(), " ")
	return strings.ToUpper(text[:1]) + text[1:]
}

func (s Spec) pascal() string {
	var b strings.Builder
	for _, w := range s.words() {
		b.WriteString(strings.ToUpper(w[:1]) + w[1:])
	}
	return b.String()
}

func (s Spec) camel() string {
	p := s.pascal()
	return string(unicode.ToLower(rune(p[0]))) + p[1:]
}

// Output is the rendered source for a check and its test.
type Output struct {
	CheckFile, TestFile string
	Check, Test         []byte
}

type view struct {
	Spec
	Package, Title, Pascal, Camel, SeverityName, ProviderConst, Provider string
}

// Render generates gofmt-clean source for the spec.
func Render(s Spec) (Output, error) { return renderWith(s, checkTemplate, testTemplate) }

func renderWith(s Spec, checkT, testT *template.Template) (Output, error) {
	if err := s.Validate(); err != nil {
		return Output{}, err
	}
	sev, _ := contracts.ParseSeverity(s.Severity) // validated above
	v := view{
		Spec: s, Package: s.pkg(), Title: s.title(), Pascal: s.pascal(), Camel: s.camel(),
		SeverityName: "Severity" + strings.ToUpper(string(sev)[:1]) + string(sev)[1:], ProviderConst: providers[s.provider()], Provider: s.provider(),
	}
	base := strings.Join(s.words(), "_")
	check, err := execute(checkT, v)
	if err != nil {
		return Output{}, err
	}
	test, err := execute(testT, v)
	if err != nil {
		return Output{}, err
	}
	return Output{CheckFile: base + ".go", TestFile: base + "_test.go", Check: check, Test: test}, nil
}

// execute renders a template and gofmts the result. Template execution
// cannot fail for a validated view, so only gofmt errors are reported.
func execute(t *template.Template, v view) ([]byte, error) {
	var buf bytes.Buffer
	_ = t.Execute(&buf, v)
	return format.Source(buf.Bytes())
}

// Run is the program behind skills/authoring-timmy-checks/scripts/newcheck.
// It returns the process exit code: 0 ok, 1 failure, 2 usage.
func Run(args []string, stdout, stderr io.Writer) int {
	var s Spec
	var out string
	fl := flag.NewFlagSet("newcheck", flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.StringVar(&s.ID, "id", "", "check id, provider.name (required)")
	fl.StringVar(&s.Title, "title", "", "one-line title (default: from the id)")
	fl.StringVar(&s.Kind, "kind", "", "resource kind the check inspects (required)")
	fl.StringVar(&s.FactKey, "fact", "", "fact key the check reads (required)")
	fl.StringVar(&s.Severity, "severity", "medium", "default severity: low, medium, high or critical")
	fl.StringVar(&s.Package, "package", "", "Go package name (default: <provider>checks)")
	fl.StringVar(&out, "out", ".", "directory to write into")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	gen, err := Render(s)
	if err != nil {
		fmt.Fprintf(stderr, "newcheck: %v\n", err)
		fl.Usage()
		return 2
	}
	files := []struct {
		name string
		data []byte
	}{{gen.CheckFile, gen.Check}, {gen.TestFile, gen.Test}}
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(out, f.name)); !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "newcheck: %s already exists; refusing to overwrite it\n", filepath.Join(out, f.name))
			return 1
		}
	}
	for _, f := range files {
		p := filepath.Join(out, f.name)
		if err := writeNew(p, f.data); err != nil {
			fmt.Fprintf(stderr, "newcheck: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "wrote", p)
	}
	fmt.Fprintf(stdout, "Next: run `go test ./%s/...`. The new test fails until the check is implemented.\n", filepath.ToSlash(out))
	return 0
}

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // source files are world-readable
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	return errors.Join(werr, f.Close())
}
