package scan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// rdsFinding is a finding on a database in env that hints at rds.failover.
func rdsFinding(t *testing.T, id, env, hint string) (contracts.Finding, contracts.Fact) {
	t.Helper()
	r := contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "rds.db_instance", ID: id, Account: "123456789012", Region: "eu-west-1", Environment: env}
	fact, err := contracts.NewFact(r, "multi_az", false, "test", t0)
	if err != nil {
		t.Fatal(err)
	}
	meta := contracts.CheckMeta{ID: "aws.rds.single_az", Title: "single AZ", Provider: "aws", ResourceKinds: []string{r.Kind}, DefaultSeverity: contracts.SeverityHigh, Docs: "d"}
	f, err := contracts.NewFinding(meta, r, contracts.FindingInput{Detail: "d", BlastRadius: "b", Remediation: "r", Evidence: []string{fact.ID}, ExperimentHint: hint})
	if err != nil {
		t.Fatal(err)
	}
	return f, fact
}

func newDrafter(t *testing.T, level contracts.Level) (*drafter, *audit.Recorder) {
	t.Helper()
	cfg := config.Default()
	cfg.Level = level
	cfg.Environments = map[string]config.Environment{"staging": {}, "prod": {Protected: true}}
	cfg.Outputs.OutDir = filepath.Join(t.TempDir(), "out")
	rec := &audit.Recorder{}
	return &drafter{cfg: cfg, stateDir: t.TempDir(), actor: "user:sam", clock: contracts.FixedClock(t0), sink: rec}, rec
}

func TestDraftsAreOnlyMadeFromLevelOne(t *testing.T) {
	f, fact := rdsFinding(t, "db-1", "staging", "rds.failover")
	d, rec := newDrafter(t, contracts.LevelTattletale)
	got, err := d.draft(context.Background(), []contracts.Finding{f}, contracts.NewFactIndex(fact))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.drafts) != 0 || got.refused != 0 || got.skipped != 0 || len(rec.Events()) != 0 {
		t.Fatalf("level 0 must do nothing: %+v, audit %v", got, rec.Kinds())
	}
	if _, err := os.Stat(d.cfg.Outputs.OutDir); !os.IsNotExist(err) {
		t.Errorf("level 0 wrote %s", d.cfg.Outputs.OutDir)
	}
}

func TestLevelOneWritesApprovedDraftsAfterTheRefereeDecides(t *testing.T) {
	f, fact := rdsFinding(t, "db-1", "staging", "rds.failover")
	d, rec := newDrafter(t, contracts.LevelDare)
	got, err := d.draft(context.Background(), []contracts.Finding{f}, contracts.NewFactIndex(fact))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.drafts) != 1 || got.drafts[0].Request.FindingID != f.ID || got.refused != 0 {
		t.Fatalf("drafts = %+v", got)
	}
	if diff := cmp.Diff([]string{"policy.decision", "experiment.drafted"}, rec.Kinds()); diff != "" {
		t.Errorf("audit order (-want +got):\n%s", diff)
	}
	if rec.Events()[0].Payload["allowed"] != true || rec.Events()[1].Actor != "user:sam" {
		t.Errorf("events = %+v", rec.Events())
	}
	files, _ := os.ReadDir(filepath.Join(d.cfg.Outputs.OutDir, "experiments"))
	if len(files) != 2 { // the rendered draft and its request
		t.Errorf("files = %v", files)
	}
}

func TestRefusedDraftsAreAuditedAndNeverWritten(t *testing.T) {
	prod, factP := rdsFinding(t, "db-prod", "prod", "rds.failover")
	d, rec := newDrafter(t, contracts.LevelDare)
	got, err := d.draft(context.Background(), []contracts.Finding{prod}, contracts.NewFactIndex(factP))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.drafts) != 0 || got.refused != 1 {
		t.Fatalf("protected environment: %+v", got)
	}
	if diff := cmp.Diff([]string{"policy.decision", "draft.refused"}, rec.Kinds()); diff != "" {
		t.Errorf("audit (-want +got):\n%s", diff)
	}
	if reasons := rec.Events()[1].Payload["reasons"]; !strings.Contains(fmt.Sprint(reasons), "protected") {
		t.Errorf("the refusal must say why: %v", reasons)
	}
	if _, err := os.Stat(d.cfg.Outputs.OutDir); !os.IsNotExist(err) {
		t.Error("a refused draft left files behind")
	}
}

func TestGroundedRefusesEveryDraft(t *testing.T) {
	f, fact := rdsFinding(t, "db-1", "staging", "rds.failover")
	d, _ := newDrafter(t, contracts.LevelDare)
	if err := (killswitch.Switch{Dir: d.stateDir}).Engage("game day over", "sam", t0); err != nil {
		t.Fatal(err)
	}
	got, err := d.draft(context.Background(), []contracts.Finding{f}, contracts.NewFactIndex(fact))
	if err != nil || got.refused != 1 || len(got.drafts) != 0 {
		t.Fatalf("grounded: %+v, err %v", got, err)
	}
}

func TestADraftTheRefereeCannotDecideIsRefused(t *testing.T) {
	f, fact := rdsFinding(t, "db-1", "staging", "rds.failover")
	d, rec := newDrafter(t, contracts.LevelDare)
	d.sink = failOn{"policy.decision", rec}
	got, err := d.draft(context.Background(), []contracts.Finding{f}, contracts.NewFactIndex(fact))
	if err != nil {
		t.Fatalf("an Evaluate error is a refusal, not a failed scan: %v", err)
	}
	if len(got.drafts) != 0 || got.refused != 1 {
		t.Fatalf("drafts = %+v", got)
	}
	if !contains(rec.Kinds(), "draft.refused") {
		t.Errorf("audit = %v", rec.Kinds())
	}
}

// failOn fails audit events of one kind and records the rest.
type failOn struct {
	kind string
	next *audit.Recorder
}

func (f failOn) Audit(e contracts.AuditEvent) error {
	if e.Kind == f.kind {
		return errors.New("audit disk full")
	}
	return f.next.Audit(e)
}

func TestFindingsThatCannotBeDraftedAreSkippedWithAReason(t *testing.T) {
	noHint, k1 := rdsFinding(t, "db-1", "staging", "")
	notInCatalog, k2 := rdsFinding(t, "db-2", "staging", "ec2.terminate_one") // not valid for an RDS instance
	unknownEnv, k3 := rdsFinding(t, "db-3", "", "rds.failover")
	d, rec := newDrafter(t, contracts.LevelDare)
	got, err := d.draft(context.Background(), []contracts.Finding{noHint, notInCatalog, unknownEnv}, contracts.NewFactIndex(k1, k2, k3))
	if err != nil {
		t.Fatal(err)
	}
	if got.skipped != 2 || got.refused != 0 || len(got.drafts) != 0 {
		t.Fatalf("result = %+v", got)
	}
	if diff := cmp.Diff([]string{"draft.skipped", "draft.skipped"}, rec.Kinds()); diff != "" {
		t.Errorf("audit (-want +got):\n%s", diff)
	}
	for _, e := range rec.Events() {
		if e.Payload["reason"] == "" || e.Payload["finding_id"] == "" {
			t.Errorf("skip event lacks finding or reason: %+v", e.Payload)
		}
	}
}

func TestADraftThatCannotBeRenderedIsSkipped(t *testing.T) {
	// A workload finding hinting a node action: the renderer needs a node target.
	r := contracts.ResourceRef{Provider: contracts.ProviderK8s, Kind: "apps/v1/Deployment", ID: "shop/api", Environment: "staging"}
	fact, _ := contracts.NewFact(r, "replicas", 1, "t", t0)
	meta := contracts.CheckMeta{ID: "k8s.workload.single_replica", Title: "t", Provider: "k8s", ResourceKinds: []string{r.Kind}, DefaultSeverity: contracts.SeverityHigh, Docs: "d"}
	f, err := contracts.NewFinding(meta, r, contracts.FindingInput{Detail: "d", BlastRadius: "b", Remediation: "r", Evidence: []string{fact.ID}, ExperimentHint: "k8s.node_drain_sim"})
	if err != nil {
		t.Fatal(err)
	}
	d, rec := newDrafter(t, contracts.LevelDare)
	got, err := d.draft(context.Background(), []contracts.Finding{f}, contracts.NewFactIndex(fact))
	if err != nil || got.skipped != 1 || len(got.drafts) != 0 {
		t.Fatalf("result = %+v, err %v", got, err)
	}
	if !contains(rec.Kinds(), "draft.skipped") {
		t.Errorf("audit = %v", rec.Kinds())
	}
}

func TestDraftingFailsWhenItCannotWriteOrAudit(t *testing.T) {
	f, fact := rdsFinding(t, "db-1", "staging", "rds.failover")
	ix := contracts.NewFactIndex(fact)

	d, _ := newDrafter(t, contracts.LevelDare)
	if err := os.WriteFile(d.cfg.Outputs.OutDir, nil, 0o600); err != nil { // out_dir is a file
		t.Fatal(err)
	}
	if _, err := d.draft(context.Background(), []contracts.Finding{f}, ix); err == nil {
		t.Error("an unwritable out_dir must fail the scan")
	}

	d, rec := newDrafter(t, contracts.LevelDare)
	d.sink = failOn{"experiment.drafted", rec}
	if _, err := d.draft(context.Background(), []contracts.Finding{f}, ix); err == nil || !strings.Contains(err.Error(), "audit disk full") {
		t.Errorf("err = %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(d.cfg.Outputs.OutDir, "experiments")); len(entries) != 0 {
		t.Errorf("unaudited drafts on disk: %v", entries)
	}

	// Refusals and skips that cannot be audited fail the scan too: every decision is on record.
	prod, kp := rdsFinding(t, "db-p", "prod", "rds.failover")
	d, rec = newDrafter(t, contracts.LevelDare)
	d.sink = failOn{"draft.refused", rec}
	if _, err := d.draft(context.Background(), []contracts.Finding{prod}, contracts.NewFactIndex(kp)); err == nil {
		t.Error("an unaudited refusal must fail")
	}
	bad, kb := rdsFinding(t, "db-b", "", "rds.failover")
	d, rec = newDrafter(t, contracts.LevelDare)
	d.sink = failOn{"draft.skipped", rec}
	if _, err := d.draft(context.Background(), []contracts.Finding{bad}, contracts.NewFactIndex(kb)); err == nil {
		t.Error("an unaudited skip must fail")
	}
}
