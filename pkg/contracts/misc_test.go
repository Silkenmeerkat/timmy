package contracts

import (
	"math"
	"testing"
	"time"
)

func TestLevel(t *testing.T) {
	names := map[Level]string{LevelTattletale: "tattletale", LevelDare: "dare", LevelSupervised: "supervised", LevelUnleashed: "unleashed"}
	for l, n := range names {
		if l.String() != n || !l.Valid() {
			t.Errorf("%d: String=%q Valid=%v", l, l.String(), l.Valid())
		}
	}
	if Level(7).Valid() || Level(-1).Valid() {
		t.Error("out of range levels should be invalid")
	}
	if Level(7).String() != "level(7)" {
		t.Errorf("unknown level string: %q", Level(7).String())
	}
	if !LevelTattletale.SupportedInV01() || !LevelDare.SupportedInV01() || LevelSupervised.SupportedInV01() || LevelUnleashed.SupportedInV01() {
		t.Error("v0.1 supports only levels 0 and 1")
	}
}

func TestPolicyDecisionValidate(t *testing.T) {
	d := PolicyDecision{RequestID: "exp-1", Allowed: true, Level: LevelDare, Reasons: []string{"draft only"}}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		mut   func(*PolicyDecision)
		field string
	}{
		"request":   {func(d *PolicyDecision) { d.RequestID = "" }, "request_id"},
		"level":     {func(d *PolicyDecision) { d.Level = 9 }, "level"},
		"reasons":   {func(d *PolicyDecision) { d.Reasons = nil }, "reasons"},
		"approvals": {func(d *PolicyDecision) { d.RequiredApprovals = -1 }, "required_approvals"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := PolicyDecision{RequestID: "exp-1", Level: LevelDare, Reasons: []string{"r"}}
			tc.mut(&d)
			wantField(t, d.Validate(), "policy_decision", tc.field)
		})
	}
}

func TestJobTypes(t *testing.T) {
	all := AllJobTypes()
	if len(all) != 5 {
		t.Fatalf("want 5 job types, got %d", len(all))
	}
	for _, j := range all {
		if !j.Valid() {
			t.Errorf("%s should be valid", j)
		}
	}
	if JobType("summarise").Valid() {
		t.Error("unknown job should be invalid")
	}
	// Callers must not be able to mutate the canonical list.
	all[0] = "x"
	if AllJobTypes()[0] == "x" {
		t.Error("AllJobTypes must return a copy")
	}
}

func TestOutcomeValidate(t *testing.T) {
	ok := Outcome{Job: JobRankFindings, Model: "m", Success: 1, CostUSD: 0, LatencyMS: 0}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	zero := ok
	zero.Success = 0
	if err := zero.Validate(); err != nil {
		t.Fatalf("success 0 (total failure) is a valid outcome: %v", err)
	}
	cases := map[string]struct {
		mut   func(*Outcome)
		field string
	}{
		"job":          {func(o *Outcome) { o.Job = "x" }, "job"},
		"model":        {func(o *Outcome) { o.Model = "" }, "model"},
		"success low":  {func(o *Outcome) { o.Success = -0.1 }, "success"},
		"success high": {func(o *Outcome) { o.Success = 1.1 }, "success"},
		"success nan":  {func(o *Outcome) { o.Success = math.NaN() }, "success"},
		"cost":         {func(o *Outcome) { o.CostUSD = -1 }, "cost_usd"},
		"cost nan":     {func(o *Outcome) { o.CostUSD = math.NaN() }, "cost_usd"},
		"latency":      {func(o *Outcome) { o.LatencyMS = -1 }, "latency_ms"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			o := ok
			tc.mut(&o)
			wantField(t, o.Validate(), "outcome", tc.field)
		})
	}
}

func TestNewAuditEvent(t *testing.T) {
	e, err := NewAuditEvent(t0, "policy.decision", "timmy", map[string]any{"allowed": false, "n": 2})
	if err != nil {
		t.Fatal(err)
	}
	if e.Kind != "policy.decision" || e.Actor != "timmy" || !e.At.Equal(t0) {
		t.Errorf("fields: %+v", e)
	}
	if _, isFloat := e.Payload["n"].(float64); !isFloat {
		t.Errorf("payload should be JSON-normalised, got %T", e.Payload["n"])
	}
	nilPayload, err := NewAuditEvent(t0, "scan.started", "ci", nil)
	if err != nil || nilPayload.Payload == nil {
		t.Errorf("nil payload should become empty map: %+v %v", nilPayload, err)
	}

	cases := map[string]struct {
		build func() error
		field string
	}{
		"zero time": {func() error { _, e := NewAuditEvent(time.Time{}, "k", "a", nil); return e }, "at"},
		"kind":      {func() error { _, e := NewAuditEvent(t0, "", "a", nil); return e }, "kind"},
		"actor":     {func() error { _, e := NewAuditEvent(t0, "k", "", nil); return e }, "actor"},
		"payload":   {func() error { _, e := NewAuditEvent(t0, "k", "a", map[string]any{"f": func() {}}); return e }, "payload"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) { wantField(t, tc.build(), "audit_event", tc.field) })
	}
}

func TestClocks(t *testing.T) {
	if FixedClock(t0).Now() != t0 {
		t.Error("FixedClock should return its time")
	}
	before := time.Now()
	now := SystemClock{}.Now()
	if now.Before(before) || now.Location() != time.UTC {
		t.Errorf("SystemClock should return current UTC time, got %v", now)
	}
	var _ Clock = SystemClock{}
	var _ Clock = FixedClock(t0)
}
