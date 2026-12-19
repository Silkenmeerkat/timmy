package formats

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/persona"
	"github.com/Silkenmeerkat/timmy/internal/render"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var update = flag.Bool("update", false, "rewrite golden files")

var generated = time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)

// testMetas are the checks the fixture findings come from.
var testMetas = map[string]contracts.CheckMeta{
	"tf.rds.multi_az":       {ID: "tf.rds.multi_az", Title: "RDS is single-AZ", Provider: "terraform", ResourceKinds: []string{"rds.db_instance"}, DefaultSeverity: contracts.SeverityHigh, Tags: []string{"availability"}, Docs: "d"},
	"tf.rds.backup":         {ID: "tf.rds.backup", Title: "RDS has no backups", Provider: "terraform", ResourceKinds: []string{"rds.db_instance"}, DefaultSeverity: contracts.SeverityCritical, Tags: []string{"backup"}, Serious: true, Docs: "d"},
	"tf.s3.versioning":      {ID: "tf.s3.versioning", Title: "Bucket versioning off", Provider: "terraform", ResourceKinds: []string{"s3.bucket"}, DefaultSeverity: contracts.SeverityMedium, Tags: []string{"data"}, Docs: "d"},
	"tf.nat.single_gateway": {ID: "tf.nat.single_gateway", Title: "Single NAT gateway", Provider: "terraform", ResourceKinds: []string{"ec2.nat_gateway"}, DefaultSeverity: contracts.SeverityLow, Tags: []string{"network"}, Docs: "d"},
}

func testChecks(id string) (contracts.CheckMeta, bool) {
	m, ok := testMetas[id]
	return m, ok
}

func tfRef(kind, addr string) contracts.ResourceRef {
	return contracts.ResourceRef{Provider: contracts.ProviderTerraform, Kind: kind, ID: addr}
}

func mkFinding(t *testing.T, check string, ref contracts.ResourceRef, detail string) contracts.Finding {
	t.Helper()
	f, err := contracts.NewFinding(testMetas[check], ref, contracts.FindingInput{
		Detail:      detail,
		Evidence:    []string{contracts.FactID(ref.ID, "x")},
		BlastRadius: "orders go down",
		Remediation: "enable it",
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// sampleReport is a small realistic report at the given attitude.
func sampleReport(t *testing.T, attitude int) render.Report {
	t.Helper()
	rds := mkFinding(t, "tf.rds.multi_az", tfRef("rds.db_instance", "aws_db_instance.main"), "multi_az is false")
	bak := mkFinding(t, "tf.rds.backup", tfRef("rds.db_instance", "aws_db_instance.main"), "backup retention is 0 days")
	s3 := mkFinding(t, "tf.s3.versioning", tfRef("s3.bucket", "aws_s3_bucket.logs"), "versioning is Suspended")
	nat := mkFinding(t, "tf.nat.single_gateway", tfRef("ec2.nat_gateway", "aws_nat_gateway.a"), "one gateway serves 3 AZs")
	voice1, voice2 := "", ""
	if attitude > 0 {
		voice1 = "Not joking: the database has no backups."
		voice2 = "One zone is not a plan."
	}
	return render.Report{
		ScanID:      "scan-0001",
		GeneratedAt: generated,
		Level:       0,
		Attitude:    attitude,
		FactCount:   42,
		Findings:    []contracts.Finding{nat, s3, rds, bak},
		Stories: []contracts.Story{
			{FindingIDs: []string{rds.ID}, Rank: 2, Headline: "Single-AZ database", Narrative: "The main database lives in one zone.", Voice: voice2, CitedFactIDs: rds.Evidence},
			{FindingIDs: []string{bak.ID}, Rank: 1, Headline: "No backups", Narrative: "Backups are disabled.", Voice: voice1, CitedFactIDs: bak.Evidence},
			{FindingIDs: []string{s3.ID}, Rank: 3, Headline: "Unversioned logs", Narrative: "Log bucket cannot be restored.", CitedFactIDs: s3.Evidence},
		},
		Drafts: []contracts.ExperimentDraft{{
			Request: contracts.ExperimentRequest{
				ID: "exp-1", FindingID: rds.ID, Action: "rds:failover", Engine: contracts.EngineAWSFIS,
				Environment: "staging", Targets: []contracts.ResourceRef{tfRef("rds.db_instance", "aws_db_instance.main")},
				MaxTargets: 1, MaxCapacityPct: 10, DurationS: 300, Hypothesis: "Failover completes in 120s.",
				StopConditions: []contracts.StopCondition{{Kind: contracts.StopCloudWatchAlarm, Ref: "arn:alarm"}},
			},
			Rendered: "{}", Filename: "exp-1.json",
		}},
		Grudges:     []render.Grudge{{Finding: nat, TimesSeen: 3, FirstSeen: time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)}},
		CheckErrors: []string{"aws.iam.x: access denied"},
	}
}

// testDeps use the fixture checks and the embedded persona lines.
func testDeps() deps {
	return deps{checks: testChecks, lines: persona.DefaultLines()}
}

// golden compares got with testdata/name, rewriting it under -update.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs (-want +got):\n%s", name, cmp.Diff(string(want), string(got)))
	}
}
