package contracts

import (
	"math"
	"slices"
)

// JobType is a kind of LLM work; each maps to one Agent Skill.
type JobType string

// Job types.
const (
	JobRankFindings    JobType = "rank_findings"
	JobChainStories    JobType = "chain_stories"
	JobPersonaVoice    JobType = "persona_voice"
	JobDraftExperiment JobType = "draft_experiment"
	JobRemediation     JobType = "remediation"
)

var jobTypes = []JobType{JobRankFindings, JobChainStories, JobPersonaVoice, JobDraftExperiment, JobRemediation}

// AllJobTypes returns every job type (a fresh copy).
func AllJobTypes() []JobType { return slices.Clone(jobTypes) }

// Valid reports whether j is a known job type.
func (j JobType) Valid() bool { return slices.Contains(jobTypes, j) }

// Outcome records how one model did on one job, for the router.
type Outcome struct {
	Job       JobType `json:"job"`
	Model     string  `json:"model"`
	Success   float64 `json:"success"` // 0.0–1.0, from the job's scorer
	CostUSD   float64 `json:"cost_usd"`
	LatencyMS int64   `json:"latency_ms"`
}

// Validate checks ranges.
func (o Outcome) Validate() error {
	const typ = "outcome"
	switch {
	case !o.Job.Valid():
		return invalid(typ, "job", "unknown job type %q", o.Job)
	case blank(o.Model):
		return invalid(typ, "model", "must not be empty")
	case math.IsNaN(o.Success) || o.Success < 0 || o.Success > 1:
		return invalid(typ, "success", "must be within [0, 1], got %v", o.Success)
	case math.IsNaN(o.CostUSD) || o.CostUSD < 0:
		return invalid(typ, "cost_usd", "must not be negative, got %v", o.CostUSD)
	case o.LatencyMS < 0:
		return invalid(typ, "latency_ms", "must not be negative, got %d", o.LatencyMS)
	}
	return nil
}
