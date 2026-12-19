//go:build integration

package integration

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

var updateExperimentGoldens = flag.Bool("update-experiments", false, "rewrite experiment draft goldens")

var experimentsAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

type draftCase struct {
	name     string
	resource contracts.ResourceRef
	hint     string
	extra    []string
}

func experimentCases() []draftCase {
	rds := contracts.ResourceRef{
		Provider: contracts.ProviderAWS, Kind: "rds.db_instance", ID: "arn:aws:rds:eu-west-1:123456789012:db:orders",
		Region: "eu-west-1", Account: "123456789012", Environment: "staging",
		Tags: map[string]string{"timmy": "allowed"},
	}
	deploy := contracts.ResourceRef{Provider: contracts.ProviderK8s, Kind: "apps/v1/Deployment", ID: "shop/checkout", Environment: "staging"}
	svc := contracts.ResourceRef{Provider: contracts.ProviderK8s, Kind: "v1/Service", ID: "shop/payments", Environment: "staging"}
	return []draftCase{
		{name: "fis", resource: rds, hint: "rds.failover"},
		{name: "chaos_mesh", resource: deploy, hint: "k8s.pod_kill"},
		{name: "litmus", resource: deploy, hint: "k8s.pod_kill", extra: []string{"--engine", "litmus"}},
		{name: "toxiproxy", resource: svc, hint: "dep.latency"},
	}
}

func experimentFixture(t *testing.T, c draftCase) (contracts.Finding, []contracts.Fact) {
	t.Helper()
	fact, err := contracts.NewFact(c.resource, "multi_az", false, "fixture:experiments", experimentsAt)
	if err != nil {
		t.Fatal(err)
	}
	meta := contracts.CheckMeta{ID: "fixture.check", Title: "Fixture", Provider: "fixture", ResourceKinds: []string{c.resource.Kind},
		DefaultSeverity: contracts.SeverityHigh, Docs: "fixture"}
	f, err := contracts.NewFinding(meta, c.resource, contracts.FindingInput{
		Detail: "d", Evidence: []string{fact.ID}, BlastRadius: "b", Remediation: "r", ExperimentHint: c.hint,
	})
	if err != nil {
		t.Fatal(err)
	}
	return f, []contracts.Fact{fact}
}

func writeExperimentInputs(t *testing.T, dir string, level int, f contracts.Finding, facts []contracts.Fact) (findings, factsPath string) {
	t.Helper()
	cfg := "level: " + string(rune('0'+level)) + "\nenvironments:\n  staging: {}\noutputs:\n  formats: [md]\n  out_dir: ./out\n"
	if err := os.WriteFile(filepath.Join(dir, "timmy.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	findings, factsPath = filepath.Join(dir, "findings.json"), filepath.Join(dir, "facts.json")
	for path, v := range map[string]any{findings: []contracts.Finding{f}, factsPath: facts} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return findings, factsPath
}

func TestExperimentsDraftAtLevelOneWritesGoldenFiles(t *testing.T) {
	for _, c := range experimentCases() {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			f, facts := experimentFixture(t, c)
			findings, factsPath := writeExperimentInputs(t, dir, 1, f, facts)
			args := append([]string{"draft", f.ID, "--findings", findings, "--facts", factsPath}, c.extra...)
			r := harness.Run(t, dir, nil, args...)
			harness.WantCode(t, r, 0)
			if !strings.Contains(r.Stdout, "nothing was executed") {
				t.Errorf("stdout = %q", r.Stdout)
			}

			out := filepath.Join(dir, "out", "experiments")
			entries, err := os.ReadDir(out)
			if err != nil || len(entries) != 2 {
				t.Fatalf("want a draft and a request in %s, got %v (%v)", out, entries, err)
			}
			for _, e := range entries {
				got, err := os.ReadFile(filepath.Join(out, e.Name()))
				if err != nil {
					t.Fatal(err)
				}
				golden := filepath.Join(harness.ModuleRoot(), "internal", "experiments", "testdata", "draft", c.name, e.Name())
				if *updateExperimentGoldens {
					if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(golden, got, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				want, err := os.ReadFile(golden)
				if err != nil {
					t.Fatalf("%v (run with -update-experiments)", err)
				}
				if diff := cmp.Diff(string(want), string(got)); diff != "" {
					t.Errorf("%s (-want +got):\n%s", e.Name(), diff)
				}
			}
		})
	}
}

func TestExperimentsDraftRefusesAtLevelZero(t *testing.T) {
	c := experimentCases()[0]
	dir := t.TempDir()
	f, facts := experimentFixture(t, c)
	findings, factsPath := writeExperimentInputs(t, dir, 0, f, facts)
	r := harness.Run(t, dir, nil, "draft", f.ID, "--findings", findings, "--facts", factsPath)
	harness.WantCode(t, r, 1)
	if !strings.Contains(r.Stderr, "needs level 1 (dare)") || !strings.Contains(r.Stderr, "level 0 (tattletale)") {
		t.Errorf("stderr = %q", r.Stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "out")); !os.IsNotExist(err) {
		t.Errorf("level 0 must write nothing, stat err = %v", err)
	}
}

func TestExperimentsDraftRefusesWhenGrounded(t *testing.T) {
	c := experimentCases()[0]
	dir := t.TempDir()
	f, facts := experimentFixture(t, c)
	findings, factsPath := writeExperimentInputs(t, dir, 1, f, facts)
	harness.WantCode(t, harness.Run(t, dir, nil, "grounded", "--reason", "game day cancelled"), 0)
	r := harness.Run(t, dir, nil, "draft", f.ID, "--findings", findings, "--facts", factsPath)
	harness.WantCode(t, r, 3)
	if _, err := os.Stat(filepath.Join(dir, "out")); !os.IsNotExist(err) {
		t.Errorf("grounded must write nothing, stat err = %v", err)
	}
}

func TestExperimentsDraftReportsUnknownFindingAndBadAction(t *testing.T) {
	c := experimentCases()[0]
	dir := t.TempDir()
	f, facts := experimentFixture(t, c)
	findings, factsPath := writeExperimentInputs(t, dir, 1, f, facts)
	r := harness.Run(t, dir, nil, "draft", "deadbeef", "--findings", findings, "--facts", factsPath)
	harness.WantCode(t, r, 2)
	if !strings.Contains(r.Stderr, "finding 'deadbeef' not found") {
		t.Errorf("stderr = %q", r.Stderr)
	}

	bad := c
	bad.hint = "rds.delete_snapshot"
	f, facts = experimentFixture(t, bad)
	findings, factsPath = writeExperimentInputs(t, dir, 1, f, facts)
	r = harness.Run(t, dir, nil, "draft", f.ID, "--findings", findings, "--facts", factsPath)
	harness.WantCode(t, r, 1)
	want := "Action 'rds.delete_snapshot' not in catalog. Available actions for rds.db_instance: rds.failover."
	if !strings.Contains(r.Stderr, want) {
		t.Errorf("stderr = %q, want %q", r.Stderr, want)
	}
}

func TestExperimentsDraftRefusedByRefereeWritesNothing(t *testing.T) {
	c := experimentCases()[0]
	c.resource.Tags = map[string]string{"timmy": "never"}
	dir := t.TempDir()
	f, facts := experimentFixture(t, c)
	findings, factsPath := writeExperimentInputs(t, dir, 1, f, facts)
	r := harness.Run(t, dir, nil, "draft", f.ID, "--findings", findings, "--facts", factsPath)
	harness.WantCode(t, r, 1)
	if !strings.Contains(r.Stderr, "the Referee denied this draft") || !strings.Contains(r.Stderr, "FAIL deny_tags") {
		t.Errorf("stderr = %q", r.Stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "out")); !os.IsNotExist(err) {
		t.Errorf("a denied draft must write nothing, stat err = %v", err)
	}
}

func TestExperimentsDraftDeniesAnEnvironmentConfigDoesNotList(t *testing.T) {
	c := experimentCases()[0]
	c.resource.Environment = "qa"
	dir := t.TempDir()
	f, facts := experimentFixture(t, c)
	findings, factsPath := writeExperimentInputs(t, dir, 1, f, facts)
	r := harness.Run(t, dir, nil, "draft", f.ID, "--findings", findings, "--facts", factsPath)
	harness.WantCode(t, r, 1)
	if !strings.Contains(r.Stderr, "known_environment: environment is not listed in config environments") {
		t.Errorf("stderr = %q", r.Stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "out")); !os.IsNotExist(err) {
		t.Errorf("a denied draft must write nothing, stat err = %v", err)
	}
}

func TestExperimentsDraftOfATerraformFindingLeavesAnARNPlaceholder(t *testing.T) {
	c := experimentCases()[0]
	c.resource = contracts.ResourceRef{
		Provider: contracts.ProviderTerraform, Kind: "rds.db_instance", ID: "aws_db_instance.main",
		Environment: "staging", Tags: map[string]string{"env": "staging"},
	}
	dir := t.TempDir()
	f, facts := experimentFixture(t, c)
	findings, factsPath := writeExperimentInputs(t, dir, 1, f, facts)
	r := harness.Run(t, dir, nil, "draft", f.ID, "--findings", findings, "--facts", factsPath)
	harness.WantCode(t, r, 0)
	entries, err := os.ReadDir(filepath.Join(dir, "out", "experiments"))
	if err != nil {
		t.Fatal(err)
	}
	var draft string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".fis.json") {
			b, err := os.ReadFile(filepath.Join(dir, "out", "experiments", e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			draft = string(b)
		}
	}
	for _, want := range []string{`"REPLACE_ME_ARN_FOR_AWS_DB_INSTANCE_MAIN"`, "Terraform address, not an ARN"} {
		if !strings.Contains(draft, want) {
			t.Errorf("draft lacks %s:\n%s", want, draft)
		}
	}
	if strings.Contains(draft, `"resourceArns": [
        "aws_db_instance.main"`) {
		t.Error("the Terraform address must not be used as an ARN")
	}
}
