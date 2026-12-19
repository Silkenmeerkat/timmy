//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

var badPlan = filepath.Join(harness.ModuleRoot(), "test", "fixtures", "terraform", "plan_bad.json")

const noLLM = "llm:\n  enabled: false\n"

// synthetic is for generated plans, whose only problem should be a single-AZ database.
const synthetic = noLLM + "checks:\n  disabled: [aws.rds.restore_untested]\n"

func TestScanTerraformPlanToSARIFWithPhysicalLocations(t *testing.T) {
	p := newProject(t)
	p.config(0, noLLM)
	r := p.run("scan", "--plan", badPlan, "--default-env", "staging", "--format", "sarif,json")
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "Scanned terraform:") || !strings.Contains(r.Stdout, "report.sarif") {
		t.Errorf("stdout:\n%s", r.Stdout)
	}

	var sarif struct {
		Runs []struct {
			Results []struct {
				RuleID    string `json:"ruleId"`
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
					} `json:"physicalLocation"`
				} `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(p.read("report.sarif"), &sarif); err != nil {
		t.Fatal(err)
	}
	if len(sarif.Runs) != 1 || len(sarif.Runs[0].Results) == 0 {
		t.Fatalf("sarif has no results: %s", p.read("report.sarif"))
	}
	if want := len(p.report().Findings); len(sarif.Runs[0].Results) != want {
		t.Errorf("sarif results = %d, findings = %d", len(sarif.Runs[0].Results), want)
	}
	for _, res := range sarif.Runs[0].Results {
		if len(res.Locations) == 0 || !strings.HasSuffix(res.Locations[0].PhysicalLocation.ArtifactLocation.URI, "plan_bad.json") {
			t.Errorf("%s has no physical location in the plan: %+v", res.RuleID, res.Locations)
		}
	}
}

func TestScanTwiceMakesGrudgesAndMarksFixedFindings(t *testing.T) {
	p := newProject(t)
	p.config(0, synthetic)
	plan := p.writePlan("plan.json", map[string]bool{"orders": false, "billing": false})
	harness.WantCode(t, p.run("scan", "--plan", plan), 0)
	first := p.report()
	if len(first.Findings) != 2 || len(first.Grudges) != 0 {
		t.Fatalf("first scan: %d findings, %d grudges", len(first.Findings), len(first.Grudges))
	}

	p.writePlan("plan.json", map[string]bool{"orders": false, "billing": true}) // billing is fixed
	r := p.run("scan", "--plan", plan)
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "Since last time: 0 new, 1 seen again, 1 fixed") {
		t.Errorf("stdout:\n%s", r.Stdout)
	}
	second := p.report()
	if len(second.Findings) != 1 || len(second.Grudges) != 1 || second.Grudges[0].TimesSeen != 2 || !contains(resourcesOf(second), "orders") {
		t.Errorf("second scan: %+v", second)
	}
	if diff := cmp.Diff([]string{"aws_db_instance.orders"}, p.openFindingResources()); diff != "" {
		t.Errorf("open findings (-want +got):\n%s", diff)
	}

	// `timmy report` re-renders the same without rescanning (the plan is gone).
	if err := os.Remove(plan); err != nil {
		t.Fatal(err)
	}
	before := p.read("report.md")
	if err := os.Remove(p.out("report.md")); err != nil {
		t.Fatal(err)
	}
	harness.WantCode(t, p.run("report"), 0)
	if diff := cmp.Diff(string(before), string(p.read("report.md"))); diff != "" {
		t.Errorf("report differs from the scan's (-scan +report):\n%s", diff)
	}
}

func TestScanRefusesWhenGrounded(t *testing.T) {
	p := newProject(t)
	p.config(0, noLLM)
	harness.WantCode(t, p.run("grounded", "--reason", "freeze"), 0)
	r := p.run("scan", "--plan", badPlan)
	harness.WantCode(t, r, 3)
	if !strings.Contains(r.Stderr, "Timmy is grounded: freeze") {
		t.Errorf("stderr = %q", r.Stderr)
	}
	for _, path := range []string{p.out("report.md"), filepath.Join(p.dir, ".timmy", "timmy.db")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("a grounded scan created %s", path)
		}
	}
}

func TestScanAtLevelOneWritesApprovedDraftsAndAuditsTheDecisions(t *testing.T) {
	p := newProject(t)
	p.config(1, noLLM)
	harness.WantCode(t, p.run("scan", "--plan", badPlan, "--default-env", "staging"), 0)

	report := p.report()
	entries, err := os.ReadDir(p.out("experiments"))
	if err != nil {
		t.Fatal(err)
	}
	n := len(report.Drafts)
	if n == 0 || len(entries) != 2*n { // each draft comes with its request
		t.Fatalf("drafts in report = %d, files = %d", n, len(entries))
	}
	kinds := p.auditKinds()
	if kinds["experiment.drafted"] != n || kinds["policy.decision"] != n || kinds["draft.refused"] != 0 || kinds["scan.completed"] != 1 {
		t.Errorf("audit = %v, want a Referee decision and a drafted event per draft", kinds)
	}
	for kind := range kinds {
		if strings.Contains(kind, "execut") {
			t.Errorf("an executor ran: audit has %q", kind)
		}
	}
}

func TestScanAtLevelOneRefusesProtectedEnvironmentsAndSaysSo(t *testing.T) {
	p := newProject(t)
	p.config(1, noLLM)
	r := p.run("scan", "--plan", badPlan, "--default-env", "prod")
	harness.WantCode(t, r, 0)

	if len(p.report().Drafts) != 0 {
		t.Error("the report lists drafts for a protected environment")
	}
	if _, err := os.Stat(p.out("experiments")); !os.IsNotExist(err) {
		t.Error("files were written for a protected environment")
	}
	kinds := p.auditKinds()
	if kinds["draft.refused"] == 0 || kinds["draft.refused"] != kinds["policy.decision"] || kinds["experiment.drafted"] != 0 {
		t.Errorf("audit = %v, want every draft refused and every refusal decided by the Referee", kinds)
	}
	if !strings.Contains(r.Stdout, "0 written") {
		t.Errorf("stdout:\n%s", r.Stdout)
	}
}

func TestScanAtLevelZeroWritesNoDrafts(t *testing.T) {
	p := newProject(t)
	p.config(0, noLLM)
	harness.WantCode(t, p.run("scan", "--plan", badPlan, "--default-env", "staging"), 0)
	if _, err := os.Stat(p.out("experiments")); !os.IsNotExist(err) {
		t.Error("level 0 wrote experiments")
	}
}

func TestScanFailOnSetsTheExitCode(t *testing.T) {
	p := newProject(t)
	p.config(0, noLLM)
	r := p.run("scan", "--plan", badPlan, "--fail-on", "critical")
	harness.WantCode(t, r, 5)
	if !strings.Contains(r.Stderr, "at or above critical") {
		t.Errorf("stderr = %q", r.Stderr)
	}
	harness.WantCode(t, p.run("scan", "--plan", badPlan, "--fail-on", "bogus"), 2)
}

func TestScanUsageErrors(t *testing.T) {
	p := newProject(t)
	p.config(0, noLLM)
	harness.WantCode(t, p.run("scan"), 2) // nothing enabled
	harness.WantCode(t, p.run("report"), 2)
	harness.WantCode(t, p.run("scan", "--only", "gcp"), 2)
	harness.WantCode(t, p.run("scan", "--plan", badPlan, "--attitude", "9"), 2)
}

// bigPlan is a Terraform plan of n resources, a third of them with problems.
func bigPlan(n int) map[string]any {
	dbs := map[string]bool{}
	for i := range n {
		dbs["db"+strings.Repeat("0", 4-len(itoa(i)))+itoa(i)] = i%3 != 0
	}
	return planOf(dbs, "staging")
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func TestScanOfFiveHundredResourcesIsFast(t *testing.T) {
	p := newProject(t)
	p.config(0, synthetic)
	plan := p.writePlanFile("big.json", bigPlan(500))
	start := time.Now()
	r := p.run("scan", "--plan", plan)
	took := time.Since(start)
	harness.WantCode(t, r, 0)
	if len(p.report().Findings) != 167 {
		t.Errorf("findings = %d, want 167 (every third database is single-AZ)", len(p.report().Findings))
	}
	if took > 10*time.Second {
		t.Errorf("scan of 500 resources took %v, budget 10s", took)
	}
	t.Logf("500 resources scanned in %v", took)
}
