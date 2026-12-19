package draft

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var fixedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func rdsResource() contracts.ResourceRef {
	return contracts.ResourceRef{
		Provider: contracts.ProviderAWS, Kind: "rds.db_instance", ID: "arn:aws:rds:eu-west-1:123456789012:db:orders",
		Region: "eu-west-1", Account: "123456789012", Environment: "staging",
	}
}

func deployResource() contracts.ResourceRef {
	return contracts.ResourceRef{Provider: contracts.ProviderK8s, Kind: "apps/v1/Deployment", ID: "shop/checkout", Environment: "staging"}
}

var meta = contracts.CheckMeta{
	ID: "test.check", Title: "t", Provider: "test", ResourceKinds: []string{"x"},
	DefaultSeverity: contracts.SeverityHigh, Docs: "d",
}

// fixture builds a valid finding for r citing one fact that is in the index.
func fixture(t *testing.T, r contracts.ResourceRef, hint string) (contracts.Finding, *contracts.FactIndex) {
	t.Helper()
	fact, err := contracts.NewFact(r, "multi_az", false, "test:source", fixedAt)
	if err != nil {
		t.Fatal(err)
	}
	f, err := contracts.NewFinding(meta, r, contracts.FindingInput{
		Detail: "d", Evidence: []string{fact.ID}, BlastRadius: "b", Remediation: "r", ExperimentHint: hint,
	})
	if err != nil {
		t.Fatal(err)
	}
	return f, contracts.NewFactIndex(fact)
}

func TestForDefaultsForAWSFinding(t *testing.T) {
	f, facts := fixture(t, rdsResource(), "rds.failover")
	got, err := For(f, facts, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	want := contracts.ExperimentRequest{
		ID:          got.ID, // checked separately below
		FindingID:   f.ID,
		Action:      "rds.failover",
		Engine:      contracts.EngineAWSFIS,
		Environment: "staging",
		Targets:     []contracts.ResourceRef{rdsResource()},
		MaxTargets:  1, MaxCapacityPct: 33, DurationS: 300,
		Hypothesis: "If arn:aws:rds:eu-west-1:123456789012:db:orders fails over to its standby, clients reconnect and recover within 300s with no data loss.",
		StopConditions: []contracts.StopCondition{{
			Kind: contracts.StopCloudWatchAlarm, Ref: "arn:aws:cloudwatch:eu-west-1:123456789012:alarm:REPLACE_ME_STOP_ALARM",
		}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("(-want +got):\n%s", diff)
	}
	if len(got.ID) != 16 {
		t.Errorf("id = %q, want 16 hex chars", got.ID)
	}
	if err := got.Validate(); err != nil {
		t.Errorf("request invalid: %v", err)
	}
}

func TestForIsDeterministicAndIDDependsOnAction(t *testing.T) {
	f, facts := fixture(t, rdsResource(), "rds.failover")
	a, _ := For(f, facts, config.Default())
	b, _ := For(f, facts, config.Default())
	if diff := cmp.Diff(a, b); diff != "" {
		t.Fatalf("not deterministic:\n%s", diff)
	}
	g := f
	g.ExperimentHint = "ec2.terminate_one"
	g.Resource.Kind = "ec2.instance"
	g.ID = contracts.FindingID(g.CheckID, g.Resource) // kind is part of the resource's identity
	c, err := For(g, facts, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	if c.ID == a.ID {
		t.Error("request id must depend on the action")
	}
}

func TestForKubernetesFindingUsesPrometheusPlaceholder(t *testing.T) {
	f, facts := fixture(t, deployResource(), "k8s.pod_kill")
	got, err := For(f, facts, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	if got.Engine != contracts.EngineChaosMesh {
		t.Errorf("engine = %s", got.Engine)
	}
	want := []contracts.StopCondition{{Kind: contracts.StopPrometheusQuery, Ref: "REPLACE_ME_PROMQL", Threshold: "REPLACE_ME"}}
	if diff := cmp.Diff(want, got.StopConditions); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}

func TestForAWSPlaceholdersWhenRegionAndAccountUnknown(t *testing.T) {
	r := rdsResource()
	r.Region, r.Account = "", ""
	f, facts := fixture(t, r, "rds.failover")
	got, err := For(f, facts, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	if ref := got.StopConditions[0].Ref; ref != "arn:aws:cloudwatch:REGION:ACCOUNT_ID:alarm:REPLACE_ME_STOP_ALARM" {
		t.Errorf("ref = %q", ref)
	}
}

func TestForIsBoundedByPolicy(t *testing.T) {
	f, facts := fixture(t, rdsResource(), "rds.failover")
	cfg := config.Default()
	cfg.Policy.MaxCapacityPct, cfg.Policy.MaxDurationS = 10, 120
	got, err := For(f, facts, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got.MaxCapacityPct != 10 || got.DurationS != 120 {
		t.Errorf("pct/duration = %d/%d, want 10/120", got.MaxCapacityPct, got.DurationS)
	}
	cfg.Policy.MaxDurationS = 900 // above the action's own ceiling
	got, _ = For(f, facts, cfg)
	if got.DurationS != 300 {
		t.Errorf("duration = %d, want the action's max 300", got.DurationS)
	}
}

func TestForRejectsInvalidPolicy(t *testing.T) {
	f, facts := fixture(t, rdsResource(), "rds.failover")
	cfg := config.Default()
	cfg.Policy.MaxCapacityPct = 0
	if _, err := For(f, facts, cfg); err == nil || !strings.Contains(err.Error(), "max_capacity_pct") {
		t.Fatalf("err = %v", err)
	}
}

func TestForResolvesEnvironmentFromConfig(t *testing.T) {
	cfg := config.Default()
	cfg.Environments = map[string]config.Environment{
		"prod":    {AWSAccounts: []string{"123456789012"}},
		"cluster": {K8sContexts: []string{"kind-timmy"}},
	}
	r := rdsResource()
	r.Environment = ""
	f, facts := fixture(t, r, "rds.failover")
	got, err := For(f, facts, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got.Environment != "prod" || got.Targets[0].Environment != "prod" {
		t.Errorf("environment = %q / %q", got.Environment, got.Targets[0].Environment)
	}

	k := deployResource()
	k.Environment, k.Account = "", "kind-timmy"
	f, facts = fixture(t, k, "k8s.pod_kill")
	got, err = For(f, facts, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got.Environment != "cluster" {
		t.Errorf("k8s environment = %q", got.Environment)
	}
}

func TestForNeedsAnEnvironment(t *testing.T) {
	r := rdsResource()
	r.Environment = ""
	f, facts := fixture(t, r, "rds.failover")
	_, err := For(f, facts, config.Default())
	if err == nil || !strings.Contains(err.Error(), "has no environment") {
		t.Fatalf("err = %v", err)
	}
	k := deployResource()
	k.Environment = ""
	f, facts = fixture(t, k, "k8s.pod_kill")
	if _, err = For(f, facts, config.Default()); err == nil || !strings.Contains(err.Error(), "has no environment") {
		t.Fatalf("k8s err = %v", err)
	}
}

func TestForNeedsAnEnvironmentTellsTerraformUsersToTagIt(t *testing.T) {
	r := rdsResource()
	r.Provider, r.Account, r.Environment = contracts.ProviderTerraform, "", ""
	f, facts := fixture(t, r, "rds.failover")
	_, err := For(f, facts, config.Default())
	if err == nil || !strings.Contains(err.Error(), "has no environment") || !strings.Contains(err.Error(), "env tag") {
		t.Fatalf("err = %v, want it to point at the env tag", err)
	}
}

func TestForRejections(t *testing.T) {
	good, facts := fixture(t, rdsResource(), "rds.failover")
	tests := []struct {
		name string
		edit func(*contracts.Finding)
		want string
	}{
		{"no hint", func(f *contracts.Finding) { f.ExperimentHint = "" }, "has no experiment_hint"},
		{"hint not in catalog", func(f *contracts.Finding) { f.ExperimentHint = "rds.delete_snapshot" },
			"Action 'rds.delete_snapshot' not in catalog. Available actions for rds.db_instance: rds.failover."},
		{"wrong kind", func(f *contracts.Finding) { f.ExperimentHint = "ec2.terminate_one" },
			"does not support target kind rds.db_instance"},
		{"missing evidence", func(f *contracts.Finding) { f.Evidence = []string{"deadbeef"} },
			"cites fact deadbeef, which is not in the supplied facts"},
		{"invalid finding", func(f *contracts.Finding) { f.Evidence = nil }, "evidence"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := good
			tc.edit(&f)
			if _, err := For(f, facts, config.Default()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

type ctxKey struct{}

type fakeRefiner struct {
	reply func(contracts.ExperimentRequest) contracts.ExperimentRequest
	err   error
	got   contracts.ExperimentRequest
	ctx   context.Context
}

func (f *fakeRefiner) Refine(ctx context.Context, req contracts.ExperimentRequest) (contracts.ExperimentRequest, error) {
	f.ctx, f.got = ctx, req
	if f.err != nil {
		return contracts.ExperimentRequest{}, f.err
	}
	return f.reply(req), nil
}

func baseRequest(t *testing.T) contracts.ExperimentRequest {
	t.Helper()
	f, facts := fixture(t, rdsResource(), "rds.failover")
	req, err := For(f, facts, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestRefineAcceptsAHypothesisOnlyChange(t *testing.T) {
	base := baseRequest(t)
	r := &fakeRefiner{reply: func(q contracts.ExperimentRequest) contracts.ExperimentRequest {
		q.Hypothesis = "  Orders reconnects within 30s after failover.  "
		return q
	}}
	ctx := context.WithValue(context.Background(), ctxKey{}, "marker")
	got, err := Refine(ctx, base, r)
	if err != nil {
		t.Fatal(err)
	}
	want := base
	want.Hypothesis = "Orders reconnects within 30s after failover."
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
	if r.ctx != ctx || r.got.Hypothesis != base.Hypothesis {
		t.Error("refiner must receive the caller's context and the deterministic draft")
	}
}

func TestRefineRejectsAnyOtherChange(t *testing.T) {
	base := baseRequest(t)
	r := &fakeRefiner{reply: func(q contracts.ExperimentRequest) contracts.ExperimentRequest {
		q.Hypothesis = "Better."
		q.Action = "rds.delete_snapshot"
		q.MaxCapacityPct = 100
		q.StopConditions = nil
		return q
	}}
	_, err := Refine(context.Background(), base, r)
	want := "LLM may refine only the hypothesis, but it also changed: action, max_capacity_pct, stop_conditions"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want containing %q", err, want)
	}
}

func TestRefineRejectsBadHypotheses(t *testing.T) {
	base := baseRequest(t)
	tests := []struct{ name, hyp, want string }{
		{"blank", "   ", "hypothesis must not be blank"},
		{"newline", "line one\nline two", "hypothesis must be a single line of plain text"},
		{"control", "bell\x07", "hypothesis must be a single line of plain text"},
		{"too long", strings.Repeat("x", 401), "hypothesis must be at most 400 characters, got 401"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeRefiner{reply: func(q contracts.ExperimentRequest) contracts.ExperimentRequest { q.Hypothesis = tc.hyp; return q }}
			if _, err := Refine(context.Background(), base, r); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
	ok := strings.Repeat("é", 400) // 400 runes, 800 bytes: the limit counts characters
	r := &fakeRefiner{reply: func(q contracts.ExperimentRequest) contracts.ExperimentRequest { q.Hypothesis = ok; return q }}
	if _, err := Refine(context.Background(), base, r); err != nil {
		t.Errorf("400-rune hypothesis rejected: %v", err)
	}
}

func TestRefinePropagatesRefinerErrors(t *testing.T) {
	boom := errors.New("model unavailable")
	_, err := Refine(context.Background(), baseRequest(t), &fakeRefiner{err: boom})
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "refining hypothesis") {
		t.Fatalf("err = %v", err)
	}
}

func TestRefineValidatesAgainstTheCatalog(t *testing.T) {
	base := baseRequest(t)
	base.Action = "rds.delete_snapshot"
	r := &fakeRefiner{reply: func(q contracts.ExperimentRequest) contracts.ExperimentRequest { q.Hypothesis = "ok"; return q }}
	_, err := Refine(context.Background(), base, r)
	if err == nil || !strings.Contains(err.Error(), "Action 'rds.delete_snapshot' not in catalog. Available actions for rds.db_instance: rds.failover.") {
		t.Fatalf("err = %v", err)
	}
}

func TestJobIsDraftExperiment(t *testing.T) {
	if Job != contracts.JobDraftExperiment {
		t.Fatalf("Job = %s", Job)
	}
}
