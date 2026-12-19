// Command pipeline is the demo stand-in for `timmy scan` until M2 wires it: it
// runs the Terraform scout over a plan file, runs every registered check, builds
// deterministic stories, and renders the report in every format. It also writes
// facts.json and findings.json so `timmy draft` can be demonstrated on the result.
//
// It lives under test/ because it is demo scaffolding, not product code.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Silkenmeerkat/timmy/internal/brain/stories"
	"github.com/Silkenmeerkat/timmy/internal/checks/engine"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/render"
	"github.com/Silkenmeerkat/timmy/internal/render/formats"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"

	_ "github.com/Silkenmeerkat/timmy/internal/checks/aws"
	_ "github.com/Silkenmeerkat/timmy/internal/checks/k8s"
	_ "github.com/Silkenmeerkat/timmy/internal/scouts/terraform"
)

func main() {
	plan := flag.String("plan", "test/fixtures/terraform/plan_bad.json", "terraform show -json output to scan")
	out := flag.String("out", "demo/out", "directory for the report and the JSON hand-offs")
	attitude := flag.Int("attitude", 2, "persona attitude 0-3 (0 = no persona)")
	env := flag.String("env", "staging", "environment for resources without an env tag")
	flag.Parse()
	if err := run(*plan, *out, *attitude, *env); err != nil {
		fmt.Fprintln(os.Stderr, "pipeline:", err)
		os.Exit(1)
	}
}

func run(plan, out string, attitude int, env string) error {
	cfg := config.Default()
	cfg.Scouts.Terraform.Enabled = true
	cfg.Scouts.Terraform.StateFiles = []string{plan}

	factory, ok := scout.Lookup("terraform")
	if !ok {
		return fmt.Errorf("terraform scout not registered")
	}
	now := time.Now().UTC().Truncate(time.Second)
	s, err := factory(cfg, scout.Env{Clock: contracts.FixedClock(now)})
	if err != nil {
		return err
	}
	ix := contracts.NewFactIndex()
	if err := s.Collect(context.Background(), func(f contracts.Fact) { ix.Add(f) }); err != nil {
		return err
	}

	findings, checkErrs := engine.Run(context.Background(), ix, cfg, check.All())
	resolveEnvironments(findings, env)
	errs := make([]string, 0, len(checkErrs))
	for _, e := range checkErrs {
		errs = append(errs, e.Error())
	}
	report := render.Report{
		ScanID:      "demo-" + now.Format("20060102T150405Z"),
		GeneratedAt: now,
		Attitude:    attitude,
		FactCount:   len(ix.All()),
		Facts:       ix.All(),
		Findings:    findings,
		Stories:     stories.Deterministic(findings).Stories,
		CheckErrors: errs,
	}

	rs, err := formats.Select([]string{"md", "html", "json"})
	if err != nil {
		return err
	}
	paths, err := formats.WriteAll(out, report, append(rs, formats.SARIF()))
	if err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(out, "facts.json"), ix.All()); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(out, "findings.json"), findings); err != nil {
		return err
	}

	fmt.Printf("scanned %s: %d facts, %d findings, %d check errors\n", plan, report.FactCount, len(findings), len(errs))
	for _, f := range findings {
		fmt.Printf("  %-9s %-32s %s  (%s)\n", f.Severity, f.CheckID, f.Resource.ID, f.ID)
	}
	for _, p := range paths {
		fmt.Println("wrote", p)
	}
	return nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

// resolveEnvironments stands in for M2's scan: the Terraform scout leaves
// ResourceRef.Environment empty (Terraform resources carry no account), so the
// demo takes the `env` tag when present and fallback otherwise. Without an
// environment `timmy draft` fails closed.
func resolveEnvironments(findings []contracts.Finding, fallback string) {
	for i := range findings {
		r := &findings[i].Resource
		if r.Environment != "" {
			continue
		}
		r.Environment = fallback
		if tag := r.Tags["env"]; tag != "" {
			r.Environment = tag
		}
	}
}
