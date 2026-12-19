package renderers

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	fisMinDurationS    = 60  // AWS FIS actions accept durations of one minute or more
	fisMaxDescription  = 512 // CreateExperimentTemplate description limit, in characters
	secondsPerMinute   = 60
	fisTargetName      = "Target"
	fisActionName      = "Run"
	fisAlarmSource     = "aws:cloudwatch:alarm"
	fisAZFilterPath    = "Placement.AvailabilityZone"
	fisAccountFallback = "ACCOUNT_ID"
)

type fisFilter struct {
	Path   string   `json:"path"`
	Values []string `json:"values"`
}

type fisTarget struct {
	ResourceType  string            `json:"resourceType"`
	ResourceTags  map[string]string `json:"resourceTags,omitempty"`
	ResourceArns  []string          `json:"resourceArns,omitempty"`
	Filters       []fisFilter       `json:"filters,omitempty"`
	SelectionMode string            `json:"selectionMode"`
}

type fisAction struct {
	ActionID    string            `json:"actionId"`
	Description string            `json:"description"`
	Parameters  map[string]string `json:"parameters,omitempty"`
	Targets     map[string]string `json:"targets"`
}

type fisStop struct {
	Source string `json:"source"`
	Value  string `json:"value"`
}

type fisOptions struct {
	AccountTargeting          string `json:"accountTargeting"`
	EmptyTargetResolutionMode string `json:"emptyTargetResolutionMode"`
}

type fisTemplate struct {
	Description       string               `json:"description"`
	Targets           map[string]fisTarget `json:"targets"`
	Actions           map[string]fisAction `json:"actions"`
	StopConditions    []fisStop            `json:"stopConditions"`
	RoleArn           string               `json:"roleArn"`
	Tags              map[string]string    `json:"tags"`
	ExperimentOptions fisOptions           `json:"experimentOptions"`
}

// fisSpec maps a catalog action to its FIS action and target.
type fisSpec struct {
	actionID, resourceType, targetKey string
	params                            func(a experiments.Action, iso string) map[string]string
	filters                           func(a experiments.Action) []fisFilter
}

var fisSpecs = map[string]fisSpec{
	"ec2.terminate_one": {"aws:ec2:terminate-instances", "aws:ec2:instance", "Instances",
		func(a experiments.Action, _ string) map[string]string {
			return map[string]string{"skipOsShutdown": fmt.Sprint(a.BoolParam("skip_os_shutdown"))}
		}, nil},
	"ec2.az_outage_sim": {"aws:ec2:stop-instances", "aws:ec2:instance", "Instances",
		func(_ experiments.Action, iso string) map[string]string {
			return map[string]string{"startInstancesAfterDuration": iso, "completeIfInstancesTerminated": "true"}
		},
		func(a experiments.Action) []fisFilter {
			return []fisFilter{{Path: fisAZFilterPath, Values: []string{a.StrParam("az")}}}
		}},
	"rds.failover": {"aws:rds:reboot-db-instances", "aws:rds:db", "DBInstances",
		func(a experiments.Action, _ string) map[string]string {
			return map[string]string{"forceFailover": fmt.Sprint(a.BoolParam("force_failover"))}
		}, nil},
	"elasticache.failover": {"aws:elasticache:replicationgroup-interrupt-az-power", "aws:elasticache:replicationgroup", "ReplicationGroups",
		func(_ experiments.Action, iso string) map[string]string { return map[string]string{"duration": iso} }, nil},
	"network.blackhole_az": {"aws:network:disrupt-connectivity", "aws:ec2:subnet", "Subnets",
		func(a experiments.Action, iso string) map[string]string {
			return map[string]string{"scope": a.StrParam("scope"), "duration": iso}
		}, nil},
}

// FIS renders an AWS FIS experiment template (CreateExperimentTemplate body).
// Targets are tag-based when the target carries tags, otherwise listed by ARN.
// The role ARN is a placeholder the operator must fill in.
func FIS(req contracts.ExperimentRequest, a experiments.Action) (string, error) {
	spec, ok := fisSpecs[a.ID]
	if !ok {
		return "", fmt.Errorf("no AWS FIS mapping for action '%s'", a.ID)
	}
	if req.DurationS < fisMinDurationS {
		return "", fmt.Errorf("duration_s must be at least %d for AWS FIS, got %d", fisMinDurationS, req.DurationS)
	}
	var stops []fisStop
	for _, s := range req.StopConditions {
		if s.Kind == contracts.StopCloudWatchAlarm {
			stops = append(stops, fisStop{Source: fisAlarmSource, Value: s.Ref})
		}
	}
	if len(stops) == 0 {
		return "", errors.New("aws_fis needs at least one cloudwatch_alarm stop condition")
	}
	first := req.Targets[0]
	account := first.Account
	if account == "" {
		account = fisAccountFallback
	}
	tgt := fisTarget{ResourceType: spec.resourceType, SelectionMode: fmt.Sprintf("COUNT(%d)", req.MaxTargets)}
	note := selectTargets(&tgt, req.Targets)
	if spec.filters != nil {
		tgt.Filters = spec.filters(a)
	}
	params := spec.params(a, isoDuration(req.DurationS))
	desc := fmt.Sprintf("Timmy draft: %s on %s (finding %s).%s Hypothesis: %s", a.ID, first.ID, req.FindingID, note, req.Hypothesis)
	if r := []rune(desc); len(r) > fisMaxDescription {
		desc = string(r[:fisMaxDescription])
	}
	tpl := fisTemplate{
		Description: desc,
		Targets:     map[string]fisTarget{fisTargetName: tgt},
		Actions: map[string]fisAction{fisActionName: {
			ActionID:    spec.actionID,
			Description: a.Description,
			Parameters:  params,
			Targets:     map[string]string{spec.targetKey: fisTargetName},
		}},
		StopConditions: stops,
		RoleArn:        "arn:aws:iam::" + account + ":role/REPLACE_ME_FIS_EXPERIMENT_ROLE",
		Tags: map[string]string{
			"timmy:action": a.ID, "timmy:draft": "true", "timmy:finding": req.FindingID, "timmy:request": req.ID,
		},
		ExperimentOptions: fisOptions{AccountTargeting: "single-account", EmptyTargetResolutionMode: "fail"},
	}
	b, _ := json.MarshalIndent(tpl, "", "  ") // plain structs of strings cannot fail to marshal
	return string(b) + "\n", nil
}

// selectTargets says which resources the experiment hits: a Terraform address
// is not an ARN, and a planned resource's tags say nothing about what is
// deployed, so it leaves an ARN placeholder for the operator and returns a note
// for the description; otherwise targets are tag-based when tagged, else listed
// by ARN.
func selectTargets(tgt *fisTarget, targets []contracts.ResourceRef) (note string) {
	first := targets[0]
	if first.Provider == contracts.ProviderTerraform {
		placeholder := arnPlaceholder(first.ID)
		tgt.ResourceArns = []string{placeholder}
		return fmt.Sprintf(" The target is a Terraform address, not an ARN: replace %s with the deployed resource's ARN.", placeholder)
	}
	if len(first.Tags) > 0 {
		tgt.ResourceTags = first.Tags
		return ""
	}
	for _, t := range targets {
		tgt.ResourceArns = append(tgt.ResourceArns, t.ID)
	}
	return ""
}

// arnPlaceholder turns a Terraform address into REPLACE_ME_ARN_FOR_<ADDRESS>,
// keeping letters and digits and joining the rest with single underscores.
func arnPlaceholder(address string) string {
	parts := strings.FieldsFunc(strings.ToUpper(address), func(r rune) bool {
		return (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	})
	return "REPLACE_ME_ARN_FOR_" + strings.Join(parts, "_")
}

// isoDuration formats seconds as an ISO 8601 duration: whole minutes as PTnM,
// anything else as PTnS.
func isoDuration(s int) string {
	if s%secondsPerMinute == 0 {
		return fmt.Sprintf("PT%dM", s/secondsPerMinute)
	}
	return fmt.Sprintf("PT%dS", s)
}
