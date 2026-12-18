// Package validate checks the output of the drafting-chaos-experiments skill.
//
// Timmy runs Validate on every ExperimentRequest the model produces and feeds
// the messages back to the model; the model never runs it. It reuses the
// experiments catalog validation, so the messages list the allowed actions for
// the target's resource kind. Required packages: none beyond the standard
// library and Timmy itself.
package validate

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// templateHint ends every shape error so the model knows what to produce.
const templateHint = "Output must be one JSON object with the ExperimentRequest fields"

// Validate returns nothing when output is a valid ExperimentRequest, otherwise
// one specific, fixable message per problem. output may be an
// ExperimentRequest, a pointer to one, a decoded JSON object, JSON text or
// JSON bytes.
func Validate(output any) []string {
	raw, err := toJSON(output)
	if err != nil {
		return []string{"Output cannot be encoded as JSON: " + err.Error()}
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return []string{templateHint + ", but it could not be read as one: " + err.Error()}
	}
	if obj == nil {
		return []string{templateHint + ", but it is null."}
	}
	allowed := allowedFields()
	var msgs []string
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		if !slices.Contains(allowed, k) {
			msgs = append(msgs, fmt.Sprintf("Field '%s' is not part of ExperimentRequest. Remove it. Allowed fields: %s.", k, strings.Join(allowed, ", ")))
		}
	}
	if len(msgs) > 0 {
		return msgs
	}
	var req contracts.ExperimentRequest
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return []string{"ExperimentRequest does not match the template: " + err.Error()}
	}
	msgs = experiments.Default().Validate(req)
	if strings.TrimSpace(req.Hypothesis) != "" {
		if m := experiments.CheckHypothesis(req.Hypothesis); m != "" {
			msgs = append(msgs, m)
		}
	}
	return msgs
}

func toJSON(output any) ([]byte, error) {
	if s, ok := output.(string); ok {
		return []byte(s), nil
	}
	if b, ok := output.([]byte); ok {
		return b, nil
	}
	return json.Marshal(output)
}

// allowedFields lists the JSON field names of ExperimentRequest in template
// order, taken from the contract itself so it cannot drift.
func allowedFields() []string {
	b, _ := json.Marshal(contracts.ExperimentRequest{}) // a plain struct always marshals
	var ordered []string
	dec := json.NewDecoder(strings.NewReader(string(b)))
	_, _ = dec.Token() // opening brace
	for dec.More() {
		tok, _ := dec.Token() // key
		ordered = append(ordered, tok.(string))
		var skip json.RawMessage
		_ = dec.Decode(&skip)
	}
	return ordered
}

