// Package referee decides whether an experiment request may become a draft.
//
// The decision is made by an embedded Rego policy evaluated in-process by OPA
// (D-001). The Referee reads only structured request fields, never LLM free
// text, and fails closed: any evaluation problem yields a denial.
package referee

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/open-policy-agent/opa/v1/rego"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

//go:embed policies/timmy.rego
var policySource string

// PolicySource returns the embedded Rego policy.
func PolicySource() string { return policySource }

const (
	decisionQuery = "data.timmy.referee.decision"
	auditKind     = "policy.decision"
	auditActor    = "timmy"
)

// Context is the runtime state the Referee needs besides the request and config.
type Context struct {
	// KillSwitch is the current kill-switch state.
	KillSwitch killswitch.State
	// Catalog is the set of action ids from the experiment catalog.
	Catalog map[string]struct{}
	// Now is the current time. Business hours are judged on its wall clock.
	Now time.Time
	// Audit receives a policy.decision event per evaluation; nil discards.
	Audit audit.Sink
}

type evaluator struct{ query rego.PreparedEvalQuery }

func newEvaluator(ctx context.Context, src string) (*evaluator, error) {
	q, err := rego.New(
		rego.Query(decisionQuery),
		rego.Module("timmy.rego", src),
	).PrepareForEval(ctx)
	if err != nil {
		return nil, err
	}
	return &evaluator{query: q}, nil
}

var defaultEvaluator = sync.OnceValues(func() (*evaluator, error) {
	return newEvaluator(context.Background(), policySource)
})

// regoDecision is the shape the policy must return.
type regoDecision struct {
	Allow             bool     `json:"allow"`
	RequiredApprovals int      `json:"required_approvals"`
	Reasons           []string `json:"reasons"`
}

func (e *evaluator) decide(ctx context.Context, input map[string]any) (regoDecision, string) {
	// OPA only polls ctx now and then: a warm prepared query finishes and allows
	// even when the caller already gave up. Refuse a done context up front.
	if err := ctx.Err(); err != nil {
		return regoDecision{}, "policy evaluation failed: " + err.Error()
	}
	rs, err := e.query.Eval(ctx, rego.EvalInput(input))
	if err != nil {
		return regoDecision{}, "policy evaluation failed: " + err.Error()
	}
	if len(rs) == 0 || len(rs[0].Expressions) == 0 {
		return regoDecision{}, "policy returned no decision"
	}
	raw, _ := json.Marshal(rs[0].Expressions[0].Value) // OPA values are always JSON-encodable
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	var d regoDecision
	if err := dec.Decode(&d); err != nil || len(d.Reasons) == 0 || d.RequiredApprovals != 0 {
		return regoDecision{}, "policy returned an unreadable decision"
	}
	return d, ""
}

// Evaluate judges req under cfg and rctx. It always returns a decision: on any
// evaluation or audit failure the decision is a denial and err is non-nil.
// Every call emits a policy.decision audit event.
func Evaluate(ctx context.Context, req contracts.ExperimentRequest, cfg config.Config, rctx Context) (contracts.PolicyDecision, error) {
	return evaluateWith(ctx, defaultEvaluator, req, cfg, rctx)
}

func evaluateWith(ctx context.Context, prepare func() (*evaluator, error), req contracts.ExperimentRequest, cfg config.Config, rctx Context) (contracts.PolicyDecision, error) {
	decision := contracts.PolicyDecision{RequestID: req.ID, Level: cfg.Level}
	var failure error

	ev, err := prepare()
	if err != nil {
		failure = fmt.Errorf("referee: policy could not be prepared: %w", err)
		decision.Reasons = []string{"DENY referee: policy could not be prepared: " + err.Error()}
	} else if d, why := ev.decide(ctx, buildInput(req, cfg, rctx)); why != "" {
		failure = errors.New("referee: " + why)
		decision.Reasons = []string{"DENY referee: " + why}
	} else {
		decision.Allowed = d.Allow
		decision.Reasons = d.Reasons
		decision.RequiredApprovals = d.RequiredApprovals
	}

	if err := recordDecision(rctx, req, decision); err != nil {
		decision.Allowed = false
		decision.Reasons = append(slices.Clone(decision.Reasons), "DENY audit: decision could not be recorded: "+err.Error())
		failure = errors.Join(failure, fmt.Errorf("referee: %w", err))
	}
	return decision, failure
}

func recordDecision(rctx Context, req contracts.ExperimentRequest, d contracts.PolicyDecision) error {
	sink := rctx.Audit
	if sink == nil {
		sink = audit.Discard{}
	}
	e, err := contracts.NewAuditEvent(rctx.Now, auditKind, auditActor, map[string]any{
		"request_id":         d.RequestID,
		"finding_id":         req.FindingID,
		"action":             req.Action,
		"environment":        req.Environment,
		"allowed":            d.Allowed,
		"level":              int(d.Level),
		"required_approvals": d.RequiredApprovals,
		"reasons":            d.Reasons,
	})
	if err != nil {
		return err
	}
	return sink.Audit(e)
}

// buildInput flattens the request, config and context into the structured
// document the policy reads. Free-text fields are deliberately left out.
func buildInput(req contracts.ExperimentRequest, cfg config.Config, rctx Context) map[string]any {
	targets := make([]any, 0, len(req.Targets))
	for _, t := range req.Targets {
		tags := map[string]any{}
		for k, v := range t.Tags {
			tags[k] = v
		}
		targets = append(targets, map[string]any{"environment": t.Environment, "tags": tags})
	}
	catalog := make([]any, 0, len(rctx.Catalog))
	for a := range rctx.Catalog {
		catalog = append(catalog, a)
	}
	known, protected := []any{}, []any{}
	for _, name := range slices.Sorted(maps.Keys(cfg.Environments)) {
		known = append(known, name)
		if cfg.Environments[name].Protected {
			protected = append(protected, name)
		}
	}
	deny := map[string]any{}
	for k, v := range cfg.Policy.DenyTags {
		deny[k] = v
	}
	return map[string]any{
		"level": int(cfg.Level),
		"request": map[string]any{
			"action":           req.Action,
			"environment":      req.Environment,
			"max_capacity_pct": req.MaxCapacityPct,
			"duration_s":       req.DurationS,
			"stop_conditions":  len(req.StopConditions),
			"targets":          targets,
		},
		"catalog": catalog,
		"policy": map[string]any{
			"deny_tags":           deny,
			"max_capacity_pct":    cfg.Policy.MaxCapacityPct,
			"max_duration_s":      cfg.Policy.MaxDurationS,
			"business_hours_only": cfg.Policy.BusinessHoursOnly,
			"allow_protected":     cfg.Policy.AllowProtected,
		},
		"known_environments":     known,
		"protected_environments": protected,
		"kill_switch":            map[string]any{"grounded": rctx.KillSwitch.Grounded},
		"now":                    map[string]any{"weekday": int(rctx.Now.Weekday()), "hour": rctx.Now.Hour()},
	}
}
