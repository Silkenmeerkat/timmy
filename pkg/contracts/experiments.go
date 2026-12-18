package contracts

import "strings"

// Engine is the chaos engine an experiment draft targets.
type Engine string

// Supported engines.
const (
	EngineAWSFIS    Engine = "aws_fis"
	EngineChaosMesh Engine = "chaos_mesh"
	EngineLitmus    Engine = "litmus"
	EngineToxiproxy Engine = "toxiproxy"
)

// Valid reports whether e is a supported engine.
func (e Engine) Valid() bool {
	switch e {
	case EngineAWSFIS, EngineChaosMesh, EngineLitmus, EngineToxiproxy:
		return true
	}
	return false
}

// Stop condition kinds.
const (
	StopCloudWatchAlarm = "cloudwatch_alarm"
	StopPrometheusQuery = "prometheus_query"
)

// StopCondition halts an experiment when a signal fires.
type StopCondition struct {
	Kind      string `json:"kind"` // StopCloudWatchAlarm | StopPrometheusQuery
	Ref       string `json:"ref"`  // alarm ARN or PromQL
	Threshold string `json:"threshold,omitempty"`
}

// Validate checks the kind is known and ref is set.
func (s StopCondition) Validate() error {
	const typ = "stop_condition"
	if s.Kind != StopCloudWatchAlarm && s.Kind != StopPrometheusQuery {
		return invalid(typ, "kind", "unknown kind %q (want %s or %s)", s.Kind, StopCloudWatchAlarm, StopPrometheusQuery)
	}
	if blank(s.Ref) {
		return invalid(typ, "ref", "must not be empty")
	}
	return nil
}

// MaxExperimentDurationS is the hard ceiling on any experiment (one hour);
// policy may set a lower limit.
const MaxExperimentDurationS = 3600

// maxPct is the ceiling for a percentage.
const maxPct = 100

// ExperimentRequest is a structured proposal for one experiment. The Referee
// reads only these fields, never LLM free text.
type ExperimentRequest struct {
	ID             string          `json:"id"`
	FindingID      string          `json:"finding_id"`
	Action         string          `json:"action"` // must be a catalog action id
	Engine         Engine          `json:"engine"`
	Environment    string          `json:"environment"`
	Targets        []ResourceRef   `json:"targets"`
	MaxTargets     int             `json:"max_targets"`
	MaxCapacityPct int             `json:"max_capacity_pct"`
	DurationS      int             `json:"duration_s"`
	Hypothesis     string          `json:"hypothesis"`
	StopConditions []StopCondition `json:"stop_conditions"`
}

// Validate checks structural invariants. Catalog membership and policy limits
// are enforced by the experiments catalog and the Referee.
func (r ExperimentRequest) Validate() error {
	const typ = "experiment_request"
	switch {
	case blank(r.ID):
		return invalid(typ, "id", "must not be empty")
	case blank(r.FindingID):
		return invalid(typ, "finding_id", "must not be empty")
	case blank(r.Action):
		return invalid(typ, "action", "must not be empty")
	case !r.Engine.Valid():
		return invalid(typ, "engine", "unknown engine %q", r.Engine)
	case blank(r.Environment):
		return invalid(typ, "environment", "must not be empty")
	case len(r.Targets) == 0:
		return invalid(typ, "targets", "requires at least one target")
	}
	for _, t := range r.Targets {
		if err := t.Validate(); err != nil {
			return err
		}
	}
	switch {
	case r.MaxTargets < 1:
		return invalid(typ, "max_targets", "must be at least 1, got %d", r.MaxTargets)
	case r.MaxCapacityPct < 1 || r.MaxCapacityPct > maxPct:
		return invalid(typ, "max_capacity_pct", "must be 1-%d, got %d", maxPct, r.MaxCapacityPct)
	case r.DurationS < 1 || r.DurationS > MaxExperimentDurationS:
		return invalid(typ, "duration_s", "must be 1-%d, got %d", MaxExperimentDurationS, r.DurationS)
	case blank(r.Hypothesis):
		return invalid(typ, "hypothesis", "must not be empty")
	case len(r.StopConditions) == 0:
		return invalid(typ, "stop_conditions", "requires at least one stop condition")
	}
	for _, s := range r.StopConditions {
		if err := s.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// ExperimentDraft is a rendered, not-executed experiment.
type ExperimentDraft struct {
	Request  ExperimentRequest `json:"request"`
	Rendered string            `json:"rendered"` // FIS JSON / Chaos Mesh YAML / Litmus YAML
	Filename string            `json:"filename"` // bare file name, no directories
}

// Validate checks the request and that Filename is a bare file name.
func (d ExperimentDraft) Validate() error {
	const typ = "experiment_draft"
	if err := d.Request.Validate(); err != nil {
		return err
	}
	switch {
	case blank(d.Rendered):
		return invalid(typ, "rendered", "must not be empty")
	case blank(d.Filename):
		return invalid(typ, "filename", "must not be empty")
	case strings.ContainsAny(d.Filename, `/\`) || d.Filename == "." || d.Filename == "..":
		return invalid(typ, "filename", "must be a bare file name, got %q", d.Filename)
	}
	return nil
}
