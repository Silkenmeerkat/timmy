//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

var updateScanGoldens = flag.Bool("update-scan", false, "rewrite timmy scan goldens")

// seedStableMoto creates resources whose ids moto does not randomise (names and ARNs),
// so the report is byte-for-byte reproducible.
func seedStableMoto(t *testing.T, endpoint string) {
	t.Helper()
	ac := motoConfig(t, endpoint)
	ctx := context.Background()
	r := rds.NewFromConfig(ac)
	_, err := r.CreateDBInstance(ctx, &rds.CreateDBInstanceInput{
		DBInstanceIdentifier: awssdk.String("orders"), DBInstanceClass: awssdk.String("db.t3.micro"), Engine: awssdk.String("mysql"),
		MasterUsername: awssdk.String("u"), MasterUserPassword: awssdk.String("password123"), AllocatedStorage: awssdk.Int32(20),
		BackupRetentionPeriod: awssdk.Int32(0), Tags: []rdstypes.Tag{{Key: awssdk.String("env"), Value: awssdk.String("staging")}},
	})
	must(t, "orders db", err)
	_, err = r.CreateDBInstance(ctx, &rds.CreateDBInstanceInput{
		DBInstanceIdentifier: awssdk.String("ledger"), DBInstanceClass: awssdk.String("db.t3.micro"), Engine: awssdk.String("postgres"),
		MasterUsername: awssdk.String("u"), MasterUserPassword: awssdk.String("password123"), AllocatedStorage: awssdk.Int32(20),
		MultiAZ: awssdk.Bool(true), BackupRetentionPeriod: awssdk.Int32(7), DeletionProtection: awssdk.Bool(true), StorageEncrypted: awssdk.Bool(true),
		Tags: []rdstypes.Tag{{Key: awssdk.String("env"), Value: awssdk.String("staging")}},
	})
	must(t, "ledger db", err)
	s := s3.NewFromConfig(ac, func(o *s3.Options) { o.UsePathStyle = true })
	_, err = s.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: awssdk.String("neglected-bucket")})
	must(t, "bucket", err)
}

// awsEnv gives the binary credentials for the emulator, nothing else.
func awsEnv() []string {
	return []string{"AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test", "AWS_EC2_METADATA_DISABLED=true"}
}

func awsScoutConfig(endpoint string) string {
	return "scouts:\n  aws:\n    enabled: true\n    regions: [" + motoRegion + "]\n    endpoint: " + endpoint + "\n"
}

// rankingFixtures writes the fake LLM's answer for the ranking job: it puts the
// findings in reverse order and cites each finding's own evidence.
func rankingFixtures(t *testing.T, report jsonFindings) string {
	t.Helper()
	var stories []map[string]any
	for i := range report.Findings {
		f := report.Findings[len(report.Findings)-1-i]
		stories = append(stories, map[string]any{
			"finding_ids": []string{f.ID}, "rank": i + 1, "headline": "Model says: " + f.Title,
			"narrative": "The model's account of " + f.CheckID + ".", "voice": "", "cited_fact_ids": f.Evidence[:1],
		})
	}
	body, err := json.Marshal(map[string]any{"job": "rank_findings", "prompt_hash": "*", "response": map[string]any{"stories": stories}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rank.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// jsonFindings is the part of report.json the fake LLM's fixture is built from.
type jsonFindings struct {
	Findings []struct {
		ID       string   `json:"id"`
		CheckID  string   `json:"check_id"`
		Title    string   `json:"title"`
		Evidence []string `json:"evidence"`
	} `json:"findings"`
}

func compareScanGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	golden := filepath.Join("testdata", "scan", name)
	if *updateScanGoldens {
		if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run with -update-scan)", err)
	}
	if diff := cmp.Diff(string(want), string(got)); diff != "" {
		t.Errorf("%s (-want +got):\n%s", name, diff)
	}
}

func TestScanMotoWithTheFakeLLMAtAttitudeZeroAndTwo(t *testing.T) {
	harness.RequireDocker(t)
	endpoint := startMoto(t)
	seedStableMoto(t, endpoint)

	p := newProject(t)
	p.env = append(p.env, awsEnv()...)
	p.config(0, noLLM+awsScoutConfig(endpoint))

	// Without a model: deterministic stories. This also tells us the findings the fake model will rank.
	r := p.run("scan", "--attitude", "0", "--format", "md,json")
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "Scanned aws:") {
		t.Fatalf("stdout:\n%s", r.Stdout)
	}
	var found jsonFindings
	if err := json.Unmarshal(p.read("report.json"), &found); err != nil {
		t.Fatal(err)
	}
	if len(found.Findings) < 3 {
		t.Fatalf("the neglected account should yield findings, got %d", len(found.Findings))
	}
	deterministic := string(p.read("report.md"))
	if strings.Contains(deterministic, "Model says") {
		t.Fatal("the deterministic report mentions the model")
	}

	// With the fake model: its ranking and headlines, validated against real evidence.
	p.config(0, "llm:\n  enabled: true\n  models: [fake/model]\n"+awsScoutConfig(endpoint))
	p.env = append(p.env, "TIMMY_FAKE_LLM=1", "TIMMY_LLM_FIXTURES="+rankingFixtures(t, found))
	for _, attitude := range []string{"0", "2"} {
		r = p.run("scan", "--attitude", attitude, "--format", "md")
		harness.WantCode(t, r, 0)
		md := p.read("report.md")
		if !strings.Contains(string(md), "Model says: ") {
			t.Fatalf("attitude %s: the fake model's stories are not in the report:\n%s", attitude, md)
		}
		compareScanGolden(t, "moto-attitude"+attitude+".md", md)
	}
	// A call or a cache hit per scan: moto reports a moving "latest restorable time", so the prompt (and the cache key) may differ between scans.
	if kinds := p.auditKinds(); kinds["llm.call"]+kinds["llm.cache_hit"] != 2 || kinds["story.dropped"] != 0 {
		t.Errorf("audit = %v, want a model call or cache hit for each of the two scans and no dropped stories", kinds)
	}
}

func TestPartialScanDoesNotMarkOtherProvidersFindingsFixed(t *testing.T) {
	harness.RequireDocker(t)
	endpoint := startMoto(t)
	seedStableMoto(t, endpoint)

	p := newProject(t)
	p.env = append(p.env, awsEnv()...)
	p.config(0, noLLM+awsScoutConfig(endpoint)+"checks:\n  disabled: [aws.rds.restore_untested]\n")
	plan := p.writePlan(map[string]bool{"billing": false})
	harness.WantCode(t, p.run("scan", "--plan", plan), 0)
	open := p.openFindingResources()
	if !contains(open, "billing") || !contains(open, "orders") {
		t.Fatalf("both scouts should have findings: %v", open)
	}

	p.writePlan(map[string]bool{"billing": true}) // fixed in Terraform
	r := p.run("scan", "--only", "terraform", "--plan", plan)
	harness.WantCode(t, r, 0)
	after := p.openFindingResources()
	if contains(after, "billing") {
		t.Errorf("the fixed Terraform finding is still open: %v", after)
	}
	if !contains(after, "orders") {
		t.Errorf("a Terraform-only scan marked an AWS finding fixed: %v", after)
	}
}

func TestScanK3sWithoutAnLLM(t *testing.T) {
	k := startK3s(t)
	k.apply(t, "good-cluster")
	k.apply(t, "bad-cluster")
	k.applyCustom(t, "good-cluster")
	k.applyCustom(t, "bad-cluster")

	p := newProject(t)
	p.config(0, noLLM+"scouts:\n  k8s:\n    enabled: true\n    kubeconfig: "+k.kubeconfig+"\n")
	r := p.run("scan", "--format", "md,json,html")
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "Scanned k8s:") {
		t.Fatalf("stdout:\n%s", r.Stdout)
	}
	report := p.report()
	if len(report.Findings) == 0 {
		t.Fatalf("the bad cluster has findings:\n%s", r.Stdout)
	}
	checks := map[string]bool{}
	for _, f := range report.Findings {
		checks[f.CheckID] = true
	}
	for _, want := range []string{"k8s.workload.single_replica", "k8s.workload.no_pdb"} {
		if !checks[want] {
			t.Errorf("no %s finding; got %v", want, checks)
		}
	}
	for _, name := range []string{"report.md", "report.json", "report.html"} {
		if _, err := os.Stat(p.out(name)); err != nil {
			t.Error(err)
		}
	}
	if kinds := p.auditKinds(); kinds["llm.call"] != 0 {
		t.Errorf("llm.enabled is false but the model was called: %v", kinds)
	}
}
