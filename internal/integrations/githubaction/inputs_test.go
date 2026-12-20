package githubaction

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestParseInputsReadsRunnerVariables(t *testing.T) {
	got, err := ParseInputs(envOf(map[string]string{
		"INPUT_TERRAFORM-PLAN-JSON": "a.json, b.json\n\nc.json",
		"INPUT_CONFIG":              " conf/timmy.yaml ",
		"INPUT_ATTITUDE":            "2",
		"INPUT_FAIL-ON":             "high",
		"INPUT_COMMENT":             "false",
		"INPUT_SARIF":               "TRUE",
		"INPUT_GITHUB-TOKEN":        "tok",
	}))
	if err != nil {
		t.Fatal(err)
	}
	two := 2
	want := Inputs{
		PlanJSON: []string{"a.json", "b.json", "c.json"}, Config: "conf/timmy.yaml", Attitude: &two,
		FailOn: "high", Comment: false, SARIF: true, Token: "tok",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("inputs (-want +got):\n%s", diff)
	}
}

func TestParseInputsDefaults(t *testing.T) {
	got, err := ParseInputs(envOf(map[string]string{"INPUT_TERRAFORM-PLAN-JSON": "plan.json", "GITHUB_TOKEN": "envtok"}))
	if err != nil {
		t.Fatal(err)
	}
	want := Inputs{PlanJSON: []string{"plan.json"}, Comment: true, SARIF: true, Token: "envtok"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("defaults (-want +got):\n%s", diff)
	}
}

func TestParseInputsRejectsMistakes(t *testing.T) {
	for name, tc := range map[string]struct {
		env  map[string]string
		want string
	}{
		"no plan":         {map[string]string{}, "terraform-plan-json"},
		"blank plan":      {map[string]string{"INPUT_TERRAFORM-PLAN-JSON": " , \n"}, "terraform-plan-json"},
		"bad bool":        {map[string]string{"INPUT_TERRAFORM-PLAN-JSON": "p", "INPUT_COMMENT": "yes"}, "comment"},
		"bad sarif":       {map[string]string{"INPUT_TERRAFORM-PLAN-JSON": "p", "INPUT_SARIF": "maybe"}, "sarif"},
		"bad attitude":    {map[string]string{"INPUT_TERRAFORM-PLAN-JSON": "p", "INPUT_ATTITUDE": "loud"}, "attitude"},
		"attitude range":  {map[string]string{"INPUT_TERRAFORM-PLAN-JSON": "p", "INPUT_ATTITUDE": "4"}, "attitude"},
		"absolute plan":   {map[string]string{"INPUT_TERRAFORM-PLAN-JSON": "/etc/passwd"}, "inside the workspace"},
		"escaping plan":   {map[string]string{"INPUT_TERRAFORM-PLAN-JSON": "../x.json"}, "inside the workspace"},
		"escaping config": {map[string]string{"INPUT_TERRAFORM-PLAN-JSON": "p", "INPUT_CONFIG": "../timmy.yaml"}, "inside the workspace"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseInputs(envOf(tc.env))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}
