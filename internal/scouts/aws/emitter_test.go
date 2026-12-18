package aws

import (
	"errors"
	"testing"
	"time"

	"github.com/aws/smithy-go"
	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var testNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

type harness struct {
	e     *emitter
	facts []contracts.Fact
	audit *audit.Recorder
}

func newHarness(cfg config.Config) *harness {
	h := &harness{audit: &audit.Recorder{}}
	h.e = &emitter{
		cfg: cfg, clock: contracts.FixedClock(testNow), audit: h.audit,
		out:     func(f contracts.Fact) { h.facts = append(h.facts, f) },
		account: "111111111111", region: "eu-west-1",
	}
	return h
}

// values flattens emitted facts to "kind|id|key" -> value for easy comparison.
func (h *harness) values() map[string]any {
	m := map[string]any{}
	for _, f := range h.facts {
		m[f.Resource.Kind+"|"+f.Resource.ID+"|"+f.Key] = f.Value
	}
	return m
}

func (h *harness) assertFacts(t *testing.T, want map[string]any) {
	t.Helper()
	if diff := cmp.Diff(want, h.values()); diff != "" {
		t.Errorf("facts mismatch (-want +got):\n%s", diff)
	}
}

func (h *harness) gaps() []map[string]any {
	var out []map[string]any
	for _, ev := range h.audit.Events() {
		if ev.Kind == "scout.permission_gap" {
			out = append(out, ev.Payload)
		}
	}
	return out
}

func accessDenied(code string) error {
	return &smithy.GenericAPIError{Code: code, Message: "nope"}
}

func TestRefEnvironment(t *testing.T) {
	cfg := config.Default()
	cfg.Environments = map[string]config.Environment{
		"prod": {AWSAccounts: []string{"111111111111"}, Protected: true},
	}
	h := newHarness(cfg)
	tags := map[string]string{"env": "dev", "team": "x"}

	r := h.e.ref("rds.db_instance", "arn:1", tags)
	if r.Provider != contracts.ProviderAWS || r.Kind != "rds.db_instance" || r.ID != "arn:1" ||
		r.Region != "eu-west-1" || r.Account != "111111111111" {
		t.Errorf("ref basics wrong: %+v", r)
	}
	if r.Environment != "prod" {
		t.Errorf("account mapping must win over env tag (a tag must not downgrade a protected account), got %q", r.Environment)
	}
	if diff := cmp.Diff(tags, r.Tags); diff != "" {
		t.Errorf("tags: %s", diff)
	}

	h.e.account = "222222222222"
	if got := h.e.ref("k", "i", tags).Environment; got != "dev" {
		t.Errorf("unmapped account falls back to env tag, got %q", got)
	}
	if got := h.e.ref("k", "i", nil).Environment; got != "" {
		t.Errorf("no mapping and no tag means no environment, got %q", got)
	}
}

func TestFactEmitsWithSourceAndClock(t *testing.T) {
	h := newHarness(config.Default())
	r := h.e.ref("rds.db_instance", "arn:1", nil)
	h.e.fact(r, "engine", "postgres", "aws:rds:DescribeDBInstances")
	if len(h.facts) != 1 {
		t.Fatalf("want 1 fact, got %d", len(h.facts))
	}
	f := h.facts[0]
	if f.Key != "engine" || f.Value != "postgres" || f.Source != "aws:rds:DescribeDBInstances" || !f.CollectedAt.Equal(testNow) {
		t.Errorf("unexpected fact %+v", f)
	}
}

func TestInvalidFactIsAuditedNotEmitted(t *testing.T) {
	h := newHarness(config.Default())
	h.e.fact(h.e.ref("rds.db_instance", "", nil), "engine", "x", "aws:rds:DescribeDBInstances")
	if len(h.facts) != 0 {
		t.Fatalf("invalid fact must not be emitted: %+v", h.facts)
	}
	evs := h.audit.Events()
	if len(evs) != 1 || evs[0].Kind != "scout.invalid_fact" || evs[0].Payload["key"] != "engine" {
		t.Errorf("want one scout.invalid_fact audit event, got %+v", evs)
	}
}

type failingSink struct{}

func (failingSink) Audit(contracts.AuditEvent) error { return errors.New("disk full") }

func TestInvalidFactWithFailingAuditIsDropped(t *testing.T) {
	h := newHarness(config.Default())
	h.e.audit = failingSink{}
	h.e.fact(h.e.ref("k", "", nil), "k", 1, "s") // must not panic
	if len(h.facts) != 0 {
		t.Fatal("no fact expected")
	}
}

func TestFailPermissionGap(t *testing.T) {
	for _, code := range []string{"AccessDenied", "AccessDeniedException", "UnauthorizedOperation", "UnauthorizedAccess"} {
		h := newHarness(config.Default())
		if err := h.e.fail("rds", "DescribeDBInstances", accessDenied(code)); err != nil {
			t.Errorf("%s: denied must be absorbed, got %v", code, err)
		}
		want := []map[string]any{{
			"service": "rds", "operation": "DescribeDBInstances", "region": "eu-west-1",
			"account": "111111111111", "code": code,
		}}
		if diff := cmp.Diff(want, h.gaps()); diff != "" {
			t.Errorf("%s: gap payload (-want +got):\n%s", code, diff)
		}
		if ev := h.audit.Events()[0]; ev.Actor != "scout:aws" || !ev.At.Equal(testNow) {
			t.Errorf("audit actor/time wrong: %+v", ev)
		}
	}
}

func TestFailOtherErrorsPropagate(t *testing.T) {
	h := newHarness(config.Default())
	cause := errors.New("connection reset")
	err := h.e.fail("rds", "DescribeDBInstances", cause)
	if !errors.Is(err, cause) {
		t.Fatalf("want wrapped cause, got %v", err)
	}
	if got := err.Error(); got != "rds DescribeDBInstances: connection reset" {
		t.Errorf("message %q", got)
	}
	if len(h.audit.Events()) != 0 {
		t.Error("non-denied errors must not produce permission_gap")
	}
	// A different API error code is not a permission gap either.
	if err := h.e.fail("s3", "GetBucketVersioning", accessDenied("Throttling")); err == nil {
		t.Error("throttling is an error, not a gap")
	}
}

func TestFailAuditFailureSurfaces(t *testing.T) {
	h := newHarness(config.Default())
	h.e.audit = failingSink{}
	if err := h.e.fail("rds", "X", accessDenied("AccessDenied")); err == nil {
		t.Error("an unauditable permission gap must surface as an error")
	}
}

func TestIsCode(t *testing.T) {
	if !isCode(accessDenied("NoSuchBucket"), "Other", "NoSuchBucket") {
		t.Error("code in list must match")
	}
	if isCode(accessDenied("X"), "Y") || isCode(errors.New("plain"), "Y") || isCode(nil, "Y") {
		t.Error("non-matching must not match")
	}
}

func TestEmitterWithoutClockEmitsNothingAndFailsLoudly(t *testing.T) {
	h := newHarness(config.Default())
	h.e.clock = contracts.FixedClock(time.Time{}) // zero time: facts and audit events are invalid
	h.e.fact(h.e.ref("k", "id", nil), "key", 1, "src")
	if len(h.facts) != 0 {
		t.Error("a fact without a collection time must not be emitted")
	}
	if err := h.e.fail("rds", "X", accessDenied("AccessDenied")); err == nil {
		t.Error("a permission gap that cannot be audited must surface as an error")
	}
}
