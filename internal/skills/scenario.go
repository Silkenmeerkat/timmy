package skills

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
)

// Check types an eval scenario may use.
const (
	CheckContains    = "contains"     // output contains Value
	CheckNotContains = "not_contains" // output does not contain Value
	CheckMatches     = "matches"      // output matches the regular expression Value
	CheckJSON        = "json"         // output is a JSON document
	CheckValidator   = "validator"    // output is JSON and the skill's validator reports no messages
)

// Check is one expectation about a model's output.
type Check struct {
	Type  string `json:"type"`
	Value string `json:"value,omitempty"`
}

// Scenario is one line of evals/*.jsonl: an input and the checks its output
// must satisfy. It also accepts the Anthropic best-practices shape
// ({"skills", "query", "input", "expected_behavior"}); the prose in
// ExpectedBehavior documents the rubric for reviewers, and a scenario with no
// explicit Checks is checked by the skill's validator. Other fields are
// ignored.
type Scenario struct {
	ID               string          `json:"id"`
	Query            string          `json:"query,omitempty"`
	Input            json.RawMessage `json:"input"`
	Checks           []Check         `json:"checks"`
	ExpectedBehavior []string        `json:"expected_behavior,omitempty"`
}

// lineError is a problem on one line of a JSONL file.
type lineError struct {
	Line int
	Msg  string
}

var checkTypes = []string{CheckContains, CheckNotContains, CheckMatches, CheckJSON, CheckValidator}

// validate reports what is wrong with the scenario, or "".
func (s Scenario) validate() string {
	if s.ID == "" {
		return "scenario needs a non-empty \"id\""
	}
	if len(s.Input) == 0 {
		return fmt.Sprintf("scenario %q needs an \"input\"", s.ID)
	}
	if len(s.Checks) == 0 {
		return fmt.Sprintf("scenario %q needs at least one check or an expected_behavior list", s.ID)
	}
	for _, c := range s.Checks {
		if !slices.Contains(checkTypes, c.Type) {
			return fmt.Sprintf("scenario %q has unknown check type %q (use one of %v)", s.ID, c.Type, checkTypes)
		}
		if c.Value == "" && (c.Type == CheckContains || c.Type == CheckNotContains || c.Type == CheckMatches) {
			return fmt.Sprintf("scenario %q: check %q needs a \"value\"", s.ID, c.Type)
		}
		if c.Type == CheckMatches {
			if _, err := regexp.Compile(c.Value); err != nil {
				return fmt.Sprintf("scenario %q: invalid regular expression: %v", s.ID, err)
			}
		}
	}
	return ""
}

// parseScenarios reads a JSONL file. Blank lines are ignored.
func parseScenarios(data []byte) ([]Scenario, []lineError) {
	var scenarios []Scenario
	var errs []lineError
	for i, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var s Scenario
		if err := json.Unmarshal(line, &s); err != nil {
			errs = append(errs, lineError{i + 1, "not valid JSON for a scenario: " + err.Error()})
			continue
		}
		if len(s.Checks) == 0 && len(s.ExpectedBehavior) > 0 {
			s.Checks = []Check{{Type: CheckValidator}}
		}
		if msg := s.validate(); msg != "" {
			errs = append(errs, lineError{i + 1, msg})
			continue
		}
		scenarios = append(scenarios, s)
	}
	return scenarios, errs
}
