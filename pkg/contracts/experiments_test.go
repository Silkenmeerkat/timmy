package contracts

import (
	"testing"
)

func TestEngineValid(t *testing.T) {
	for _, e := range []Engine{EngineAWSFIS, EngineChaosMesh, EngineLitmus, EngineToxiproxy} {
		if !e.Valid() {
			t.Errorf("%s should be valid", e)
		}
	}
	if Engine("gremlin").Valid() {
		t.Error("unknown engine should be invalid")
	}
}

func TestStopConditionValidate(t *testing.T) {
	for _, k := range []string{StopCloudWatchAlarm, StopPrometheusQuery} {
		if err := (StopCondition{Kind: k, Ref: "x"}).Validate(); err != nil {
			t.Errorf("%s rejected: %v", k, err)
		}
	}
	wantField(t, StopCondition{Kind: "datadog", Ref: "x"}.Validate(), "stop_condition", "kind")
	wantField(t, StopCondition{Kind: StopCloudWatchAlarm}.Validate(), "stop_condition", "ref")
}

func request() ExperimentRequest {
	return ExperimentRequest{
		ID:             "exp-1",
		FindingID:      "f1",
		Action:         "rds.failover",
		Engine:         EngineAWSFIS,
		Environment:    "staging",
		Targets:        []ResourceRef{rdsRef()},
		MaxTargets:     1,
		MaxCapacityPct: 33,
		DurationS:      300,
		Hypothesis:     "Orders keeps serving with <5s of errors during failover.",
		StopConditions: []StopCondition{{Kind: StopCloudWatchAlarm, Ref: "arn:aws:cloudwatch:alarm:orders-5xx"}},
	}
}

func TestExperimentRequestValidate(t *testing.T) {
	if err := request().Validate(); err != nil {
		t.Fatal(err)
	}
	// Boundaries are inclusive.
	r := request()
	r.MaxCapacityPct, r.DurationS = 100, MaxExperimentDurationS
	if err := r.Validate(); err != nil {
		t.Fatalf("upper bounds rejected: %v", err)
	}
	r.MaxCapacityPct, r.DurationS = 1, 1
	if err := r.Validate(); err != nil {
		t.Fatalf("lower bounds rejected: %v", err)
	}

	cases := map[string]struct {
		mut   func(*ExperimentRequest)
		typ   string
		field string
	}{
		"id":            {func(r *ExperimentRequest) { r.ID = "" }, "experiment_request", "id"},
		"finding":       {func(r *ExperimentRequest) { r.FindingID = "" }, "experiment_request", "finding_id"},
		"action":        {func(r *ExperimentRequest) { r.Action = "" }, "experiment_request", "action"},
		"engine":        {func(r *ExperimentRequest) { r.Engine = "x" }, "experiment_request", "engine"},
		"environment":   {func(r *ExperimentRequest) { r.Environment = "" }, "experiment_request", "environment"},
		"no targets":    {func(r *ExperimentRequest) { r.Targets = nil }, "experiment_request", "targets"},
		"bad target":    {func(r *ExperimentRequest) { r.Targets[0].ID = "" }, "resource_ref", "id"},
		"max targets":   {func(r *ExperimentRequest) { r.MaxTargets = 0 }, "experiment_request", "max_targets"},
		"pct low":       {func(r *ExperimentRequest) { r.MaxCapacityPct = 0 }, "experiment_request", "max_capacity_pct"},
		"pct high":      {func(r *ExperimentRequest) { r.MaxCapacityPct = 101 }, "experiment_request", "max_capacity_pct"},
		"duration low":  {func(r *ExperimentRequest) { r.DurationS = 0 }, "experiment_request", "duration_s"},
		"duration high": {func(r *ExperimentRequest) { r.DurationS = MaxExperimentDurationS + 1 }, "experiment_request", "duration_s"},
		"hypothesis":    {func(r *ExperimentRequest) { r.Hypothesis = "" }, "experiment_request", "hypothesis"},
		"no stops":      {func(r *ExperimentRequest) { r.StopConditions = nil }, "experiment_request", "stop_conditions"},
		"bad stop":      {func(r *ExperimentRequest) { r.StopConditions[0].Ref = "" }, "stop_condition", "ref"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := request()
			r.Targets = []ResourceRef{rdsRef()}
			r.StopConditions = []StopCondition{request().StopConditions[0]}
			tc.mut(&r)
			wantField(t, r.Validate(), tc.typ, tc.field)
		})
	}
}

func TestExperimentDraftValidate(t *testing.T) {
	d := ExperimentDraft{Request: request(), Rendered: "{}", Filename: "exp-1.fis.json"}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		mut   func(*ExperimentDraft)
		typ   string
		field string
	}{
		"request":   {func(d *ExperimentDraft) { d.Request.Action = "" }, "experiment_request", "action"},
		"rendered":  {func(d *ExperimentDraft) { d.Rendered = "" }, "experiment_draft", "rendered"},
		"filename":  {func(d *ExperimentDraft) { d.Filename = "" }, "experiment_draft", "filename"},
		"slash":     {func(d *ExperimentDraft) { d.Filename = "../x.json" }, "experiment_draft", "filename"},
		"backslash": {func(d *ExperimentDraft) { d.Filename = `a\b.json` }, "experiment_draft", "filename"},
		"dotdot":    {func(d *ExperimentDraft) { d.Filename = ".." }, "experiment_draft", "filename"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := ExperimentDraft{Request: request(), Rendered: "{}", Filename: "exp-1.fis.json"}
			tc.mut(&d)
			wantField(t, d.Validate(), tc.typ, tc.field)
		})
	}
}
