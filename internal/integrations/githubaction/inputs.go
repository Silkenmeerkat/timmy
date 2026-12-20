package githubaction

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// maxAttitude is the highest attitude (tantrum).
const maxAttitude = 3

// Inputs are the action's inputs (see action.yml).
type Inputs struct {
	PlanJSON []string // terraform-plan-json: plan files relative to the workspace
	Config   string   // config: path of timmy.yaml relative to the workspace; empty means timmy.yaml if present
	Attitude *int     // attitude: nil keeps the configured one
	FailOn   string   // fail-on: severity at which the action fails; empty never fails
	Comment  bool     // comment: post or update the pull request comment
	SARIF    bool     // sarif: write report.sarif
	Token    string   // github-token (never logged)
}

// ParseInputs reads the inputs from the INPUT_<NAME> variables the runner sets
// for a Docker action (names are upper-cased and keep their hyphens). The token
// falls back to GITHUB_TOKEN. Paths must stay inside the workspace.
func ParseInputs(getenv func(string) string) (Inputs, error) {
	in := func(name string) string {
		return strings.TrimSpace(getenv("INPUT_" + strings.ToUpper(name)))
	}
	var out Inputs
	for _, p := range strings.FieldsFunc(in("terraform-plan-json"), func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if p = strings.TrimSpace(p); p != "" {
			out.PlanJSON = append(out.PlanJSON, p)
		}
	}
	if len(out.PlanJSON) == 0 {
		return Inputs{}, fmt.Errorf("input terraform-plan-json is required: the path of the JSON from `terraform show -json`")
	}
	for _, p := range append([]string{in("config")}, out.PlanJSON...) {
		if p != "" && !filepath.IsLocal(p) {
			return Inputs{}, fmt.Errorf("path %q must be a relative path inside the workspace", p)
		}
	}
	out.Config, out.FailOn = in("config"), in("fail-on")
	if v := in("attitude"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > maxAttitude {
			return Inputs{}, fmt.Errorf("input attitude must be 0-%d, got %q", maxAttitude, v)
		}
		out.Attitude = &n
	}
	var err error
	if out.Comment, err = boolInput("comment", in("comment")); err != nil {
		return Inputs{}, err
	}
	if out.SARIF, err = boolInput("sarif", in("sarif")); err != nil {
		return Inputs{}, err
	}
	if out.Token = in("github-token"); out.Token == "" {
		out.Token = getenv("GITHUB_TOKEN")
	}
	return out, nil
}

// boolInput parses "true" or "false" (any case); empty means true.
func boolInput(name, v string) (bool, error) {
	switch strings.ToLower(v) {
	case "", "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("input %s must be true or false, got %q", name, v)
}
