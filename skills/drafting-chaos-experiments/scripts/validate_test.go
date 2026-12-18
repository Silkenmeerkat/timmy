package validate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/internal/experiments/draft"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func goodRequest() contracts.ExperimentRequest {
	return contracts.ExperimentRequest{
		ID: "r1", FindingID: "f1", Action: "rds.failover", Engine: contracts.EngineAWSFIS, Environment: "staging",
		Targets:    []contracts.ResourceRef{{Provider: contracts.ProviderAWS, Kind: "rds.db_instance", ID: "arn:aws:rds:eu-west-1:1:db:x"}},
		MaxTargets: 1, MaxCapacityPct: 33, DurationS: 300, Hypothesis: "Clients reconnect within 60s.",
		StopConditions: []contracts.StopCondition{{Kind: contracts.StopCloudWatchAlarm, Ref: "arn:alarm"}},
	}
}

func asMap(t *testing.T, r contracts.ExperimentRequest) map[string]any {
	t.Helper()
	b, _ := json.Marshal(r)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestValidAcceptedInEveryShape(t *testing.T) {
	r := goodRequest()
	b, _ := json.Marshal(r)
	for name, in := range map[string]any{
		"struct": r, "pointer": &r, "map": asMap(t, r), "string": string(b), "bytes": b,
	} {
		if got := Validate(in); len(got) != 0 {
			t.Errorf("%s: unexpected messages %q", name, got)
		}
	}
}

func TestRejections(t *testing.T) {
	bad := func(edit func(map[string]any)) map[string]any {
		m := asMap(t, goodRequest())
		edit(m)
		return m
	}
	tests := []struct {
		name string
		in   any
		want []string
	}{
		{"uncatalogued action", bad(func(m map[string]any) { m["action"] = "rds.delete_snapshot" }),
			[]string{"Action 'rds.delete_snapshot' not in catalog. Available actions for rds.db_instance: rds.failover."}},
		{"extra field", bad(func(m map[string]any) { m["notes"] = "hi" }),
			[]string{"Field 'notes' is not part of ExperimentRequest. Remove it. Allowed fields: id, finding_id, action, engine, environment, targets, max_targets, max_capacity_pct, duration_s, hypothesis, stop_conditions."}},
		{"two extra fields sorted", bad(func(m map[string]any) { m["zeta"], m["alpha"] = 1, 2 }),
			[]string{
				"Field 'alpha' is not part of ExperimentRequest. Remove it. Allowed fields: id, finding_id, action, engine, environment, targets, max_targets, max_capacity_pct, duration_s, hypothesis, stop_conditions.",
				"Field 'zeta' is not part of ExperimentRequest. Remove it. Allowed fields: id, finding_id, action, engine, environment, targets, max_targets, max_capacity_pct, duration_s, hypothesis, stop_conditions.",
			}},
		{"nested extra field", bad(func(m map[string]any) {
			m["stop_conditions"] = []any{map[string]any{"kind": "cloudwatch_alarm", "ref": "a", "sneaky": true}}
		}), []string{`ExperimentRequest does not match the template: json: unknown field "sneaky"`}},
		{"wrong type", bad(func(m map[string]any) { m["duration_s"] = "300" }),
			[]string{"ExperimentRequest does not match the template: json: cannot unmarshal string into Go struct field ExperimentRequest.duration_s of type int"}},
		{"too long for action", bad(func(m map[string]any) { m["duration_s"] = 301 }),
			[]string{"duration_s 301 exceeds max_duration_s 300 for action 'rds.failover'."}},
		{"multi-line hypothesis", bad(func(m map[string]any) { m["hypothesis"] = "a\nb" }),
			[]string{"hypothesis must be a single line of plain text"}},
		{"not an object", "[1,2]", []string{"Output must be one JSON object with the ExperimentRequest fields, but it could not be read as one: json: cannot unmarshal array into Go value of type map[string]json.RawMessage"}},
		{"not json", "sure, here you go", []string{"Output must be one JSON object with the ExperimentRequest fields, but it could not be read as one: invalid character 's' looking for beginning of value"}},
		{"null", nil, []string{"Output must be one JSON object with the ExperimentRequest fields, but it is null."}},
		{"unencodable", make(chan int), []string{"Output cannot be encoded as JSON: json: unsupported type: chan int"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, Validate(tc.in)); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
		})
	}
}

func TestStructuralErrorsAreReported(t *testing.T) {
	r := goodRequest()
	r.StopConditions = nil
	got := Validate(r)
	if len(got) != 1 || !strings.Contains(got[0], "requires at least one stop condition") {
		t.Fatalf("got %q", got)
	}
}

func TestHypothesisLimitMatchesDrafting(t *testing.T) {
	if experiments.MaxHypothesisChars != draft.MaxHypothesisChars {
		t.Fatal("draft.MaxHypothesisChars must equal experiments.MaxHypothesisChars")
	}
}

func TestEvalsAreValidJSONLWithValidatorInputs(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "evals", "drafting.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) < 3 {
		t.Fatalf("need at least 3 evals, have %d", len(lines))
	}
	serious := false
	for _, l := range lines {
		var e struct {
			ID    string `json:"id"`
			Input struct {
				Finding struct {
					Serious bool `json:"serious"`
				} `json:"finding"`
				Request map[string]any `json:"request"`
			} `json:"input"`
			Expected []string `json:"expected_behavior"`
		}
		if err := json.Unmarshal([]byte(l), &e); err != nil || e.ID == "" || len(e.Expected) == 0 {
			t.Fatalf("bad eval line %q: %v", l, err)
		}
		serious = serious || e.Input.Finding.Serious
		if e.Input.Request != nil {
			if msgs := Validate(e.Input.Request); len(msgs) != 0 {
				t.Errorf("eval %s: its own input request fails validation: %q", e.ID, msgs)
			}
		}
	}
	if !serious {
		t.Error("evals must include a serious-issue scenario")
	}
}

func TestBlankHypothesisIsReportedOnce(t *testing.T) {
	r := goodRequest()
	r.Hypothesis = ""
	got := Validate(r)
	if len(got) != 1 || !strings.Contains(got[0], "hypothesis") {
		t.Fatalf("got %q", got)
	}
}

func TestSkillDocumentsEveryCatalogActionAndReference(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(b)
	for _, id := range experiments.Default().IDs() {
		if !strings.Contains(body, "`"+id+"`") {
			t.Errorf("SKILL.md does not list catalog action %s", id)
		}
	}
	for _, ref := range []string{"FIS.md", "CHAOS_MESH.md", "LITMUS.md", "HYPOTHESES.md"} {
		if !strings.Contains(body, "]("+ref+")") {
			t.Errorf("SKILL.md does not link %s directly", ref)
		}
		if _, err := os.Stat(filepath.Join("..", ref)); err != nil {
			t.Errorf("reference %s missing: %v", ref, err)
		}
	}
	if n := strings.Count(body, "\n"); n > 200 {
		t.Errorf("SKILL.md has %d lines; aim for under 200", n)
	}
}
