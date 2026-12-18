// Package draft turns a Finding into an ExperimentRequest and a rendered
// draft. Defaults are deterministic and bounded by config policy; the LLM may
// only refine the hypothesis text (JobType DRAFT_EXPERIMENT), and the result
// is validated against the action catalog. Nothing here executes anything.
package draft

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Job is the LLM job that may refine a draft's hypothesis.
const Job = contracts.JobDraftExperiment

const (
	idLen = 16 // hex characters of a request id, matching other Timmy ids
	// MaxHypothesisChars bounds a refined hypothesis: long enough for two
	// sentences, short enough to fit a FIS description and a Slack line.
	MaxHypothesisChars = 400
	maxTargets         = 1 // drafts start with a single target
	stopAlarmName      = "REPLACE_ME_STOP_ALARM"
	stopPromQL         = "REPLACE_ME_PROMQL"
	stopThreshold      = "REPLACE_ME"
	regionFallback     = "REGION"
	accountFallback    = "ACCOUNT_ID"
)

// For builds the deterministic ExperimentRequest for a finding's
// experiment_hint. Capacity and duration are bounded by cfg.Policy and by the
// action's own ceiling; stop conditions are placeholders for the operator.
func For(f contracts.Finding, facts *contracts.FactIndex, cfg config.Config) (contracts.ExperimentRequest, error) {
	if err := f.Validate(); err != nil {
		return contracts.ExperimentRequest{}, err
	}
	if f.ExperimentHint == "" {
		return contracts.ExperimentRequest{}, fmt.Errorf("finding %s has no experiment_hint, so there is no catalog action to draft", f.ID)
	}
	for _, id := range f.Evidence {
		if _, ok := facts.Get(id); !ok {
			return contracts.ExperimentRequest{}, fmt.Errorf("finding %s cites fact %s, which is not in the supplied facts", f.ID, id)
		}
	}
	cat := experiments.Default()
	a, ok := cat.Get(f.ExperimentHint)
	if !ok {
		return contracts.ExperimentRequest{}, errors.New(cat.NotInCatalog(f.ExperimentHint, f.Resource.Kind))
	}
	target := f.Resource
	env, ok := environment(target, cfg)
	if !ok {
		return contracts.ExperimentRequest{}, fmt.Errorf("finding %s: resource %s has no environment and its account is not mapped in config environments", f.ID, target.ID)
	}
	target.Environment = env

	duration := min(a.MaxDurationS, cfg.Policy.MaxDurationS)
	req := contracts.ExperimentRequest{
		ID:             requestID(f.ID, a.ID),
		FindingID:      f.ID,
		Action:         a.ID,
		Engine:         a.Engine,
		Environment:    env,
		Targets:        []contracts.ResourceRef{target},
		MaxTargets:     maxTargets,
		MaxCapacityPct: cfg.Policy.MaxCapacityPct,
		DurationS:      duration,
		Hypothesis:     strings.NewReplacer("{resource}", target.ID, "{duration}", strconv.Itoa(duration)).Replace(a.Hypothesis),
		StopConditions: []contracts.StopCondition{stopPlaceholder(a.Engine, target)},
	}
	if msgs := cat.Validate(req); len(msgs) > 0 {
		return contracts.ExperimentRequest{}, fmt.Errorf("finding %s: %s", f.ID, strings.Join(msgs, " "))
	}
	return req, nil
}

func requestID(findingID, action string) string {
	sum := sha256.Sum256([]byte(findingID + "\x00" + action))
	return hex.EncodeToString(sum[:])[:idLen]
}

// environment returns the resource's environment, resolving it from config
// by AWS account or Kubernetes context when the resource does not carry one.
func environment(r contracts.ResourceRef, cfg config.Config) (string, bool) {
	if r.Environment != "" {
		return r.Environment, true
	}
	lookup := cfg.EnvironmentForAWSAccount
	if r.Provider == contracts.ProviderK8s {
		lookup = cfg.EnvironmentForK8sContext
	}
	name, _, ok := lookup(r.Account)
	return name, ok
}

// stopPlaceholder is the default stop condition: an alarm ARN (FIS) or a
// PromQL expression (everything else) that the operator must replace.
func stopPlaceholder(e contracts.Engine, target contracts.ResourceRef) contracts.StopCondition {
	if e != contracts.EngineAWSFIS {
		return contracts.StopCondition{Kind: contracts.StopPrometheusQuery, Ref: stopPromQL, Threshold: stopThreshold}
	}
	region, account := target.Region, target.Account
	if region == "" {
		region = regionFallback
	}
	if account == "" {
		account = accountFallback
	}
	return contracts.StopCondition{Kind: contracts.StopCloudWatchAlarm, Ref: "arn:aws:cloudwatch:" + region + ":" + account + ":alarm:" + stopAlarmName}
}

// Refiner is the narrow interface the LLM layer implements for DRAFT_EXPERIMENT.
// It receives the deterministic draft and returns a proposed ExperimentRequest;
// Refine accepts only a changed hypothesis.
type Refiner interface {
	Refine(ctx context.Context, req contracts.ExperimentRequest) (contracts.ExperimentRequest, error)
}

// Refine asks r for a better hypothesis and returns base with only the
// hypothesis replaced. Any other change, a blank, multi-line or over-long
// hypothesis, or a catalog violation is an error naming exactly what is wrong.
func Refine(ctx context.Context, base contracts.ExperimentRequest, r Refiner) (contracts.ExperimentRequest, error) {
	got, err := r.Refine(ctx, base)
	if err != nil {
		return contracts.ExperimentRequest{}, fmt.Errorf("refining hypothesis: %w", err)
	}
	proposed := got.Hypothesis
	got.Hypothesis = base.Hypothesis
	if changed := changedFields(base, got); len(changed) > 0 {
		return contracts.ExperimentRequest{}, fmt.Errorf("LLM may refine only the hypothesis, but it also changed: %s", strings.Join(changed, ", "))
	}
	h := strings.TrimSpace(proposed)
	if h == "" {
		return contracts.ExperimentRequest{}, errors.New("hypothesis must not be blank")
	}
	if strings.ContainsFunc(h, unicode.IsControl) {
		return contracts.ExperimentRequest{}, errors.New("hypothesis must be a single line of plain text")
	}
	if n := len([]rune(h)); n > MaxHypothesisChars {
		return contracts.ExperimentRequest{}, fmt.Errorf("hypothesis must be at most %d characters, got %d", MaxHypothesisChars, n)
	}
	got.Hypothesis = h
	if msgs := experiments.Default().Validate(got); len(msgs) > 0 {
		return contracts.ExperimentRequest{}, errors.New(strings.Join(msgs, " "))
	}
	return got, nil
}

// changedFields lists the json names of fields that differ between a and b.
func changedFields(a, b contracts.ExperimentRequest) []string {
	var out []string
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	t := va.Type()
	for i := range t.NumField() {
		if !reflect.DeepEqual(va.Field(i).Interface(), vb.Field(i).Interface()) {
			name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
			out = append(out, name)
		}
	}
	return out
}
