//go:build integration

package integration

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

func copyDir(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if e.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o750)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSkillsEvalAndBaselineWriteRouterRecordsAndResults(t *testing.T) {
	work := t.TempDir()
	skills := filepath.Join(work, "myskills")
	copyDir(t, filepath.Join(skillFixtures(), "pass-job"), skills)
	if err := os.WriteFile(filepath.Join(work, "timmy.yaml"), []byte("skills:\n  paths:\n    - "+skills+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	good := filepath.Join(work, "good.json")
	bad := filepath.Join(work, "bad.json")
	if err := os.WriteFile(good, []byte(`{"s1":"Summary: ok","s2":"calm","s3":"Evidence: f1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte(`{"s1":"nothing","s2":"blame","s3":"?"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	r := harness.Run(t, work, nil, "skills", "eval", "ranking-resilience-findings", "--models", "ollama/qwen,openai/tiny", "--replay", good)
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "ollama/qwen: 3/3 (100%)") {
		t.Errorf("stdout = %q", r.Stdout)
	}
	r = harness.Run(t, work, nil, "skills", "baseline", "ranking-resilience-findings", "--models", "ollama/qwen", "--replay", bad)
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "ollama/qwen: 0/3 (0%)") {
		t.Errorf("stdout = %q", r.Stdout)
	}

	recs, err := os.ReadFile(filepath.Join(work, ".timmy", "skill-evals.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(recs), `{"skill":"ranking-resilience-findings","job":"chain_stories","model":"openai/tiny","passed":3,"total":3}`) {
		t.Errorf("records = %s", recs)
	}
	md, err := os.ReadFile(filepath.Join(skills, "ranking-resilience-findings", "EVAL_RESULTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(md), "| ollama/qwen | 3/3 (100%) | 0/3 (0%) |") {
		t.Errorf("EVAL_RESULTS.md:\n%s", md)
	}
	// The results file still lints clean.
	harness.WantCode(t, harness.Run(t, work, nil, "skills", "lint"), 0)
}

func TestSkillsEvalWithoutProviderExplainsReplay(t *testing.T) {
	work := t.TempDir()
	skills := filepath.Join(work, "s")
	copyDir(t, filepath.Join(skillFixtures(), "pass-job"), skills)
	if err := os.WriteFile(filepath.Join(work, "timmy.yaml"), []byte("skills:\n  paths:\n    - "+skills+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := harness.Run(t, work, nil, "skills", "eval", "ranking-resilience-findings", "--models", "m")
	harness.WantCode(t, r, 1)
	if !strings.Contains(r.Stderr, "--replay") {
		t.Errorf("stderr = %q", r.Stderr)
	}
}

// TestNewcheckScaffoldIsRedThenCompiles builds the scaffolder, generates a
// check into a scratch package inside the module, and asserts that the
// generated code vets and that its test fails until the check is written.
func TestNewcheckScaffoldIsRedThenCompiles(t *testing.T) {
	root := harness.ModuleRoot()
	bin := filepath.Join(t.TempDir(), "newcheck")
	build := exec.Command("go", "build", "-cover", "-covermode=atomic", "-coverpkg=./...", "-o", bin, "./skills/authoring-timmy-checks/scripts/newcheck")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building newcheck: %v\n%s", err, out)
	}
	scratch, err := os.MkdirTemp(filepath.Join(root, "internal"), "scaffold-scratch-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(scratch) })

	coverDir := os.Getenv("TIMMY_GOCOVERDIR")
	if coverDir == "" {
		coverDir = t.TempDir()
	}
	run := exec.Command(bin, "-id", "aws.rds.backup_retention", "-kind", "rds.db_instance", "-fact", "backup.retention_days", "-severity", "high", "-out", scratch)
	run.Env = append(os.Environ(), "GOCOVERDIR="+coverDir)
	if out, err := run.CombinedOutput(); err != nil || !strings.Contains(string(out), "rds_backup_retention.go") {
		t.Fatalf("newcheck: %v\n%s", err, out)
	}
	// A second run refuses to overwrite.
	again := exec.Command(bin, "-id", "aws.rds.backup_retention", "-kind", "rds.db_instance", "-fact", "backup.retention_days", "-out", scratch)
	again.Env = run.Env
	if out, err := again.CombinedOutput(); err == nil || !strings.Contains(string(out), "already exists") {
		t.Fatalf("second run should fail: %v\n%s", err, out)
	}

	pkg := "./internal/" + filepath.Base(scratch) + "/"
	vet := exec.Command("go", "vet", pkg)
	vet.Dir = root
	if out, err := vet.CombinedOutput(); err != nil {
		t.Fatalf("generated code does not vet: %v\n%s", err, out)
	}
	test := exec.Command("go", "test", pkg)
	test.Dir = root
	var out bytes.Buffer
	test.Stdout, test.Stderr = &out, &out
	if err := test.Run(); err == nil || !strings.Contains(out.String(), "violating_resource_is_reported") {
		t.Fatalf("the scaffolded test must start red for the right reason: %v\n%s", err, out.String())
	}
}
