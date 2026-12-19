# Timmy's Referee policy (v0.1).
#
# The Referee reads only structured fields of the experiment request. Free
# text (ids, descriptions, hypotheses, tag values other than the configured
# deny tags) is never consulted, and reasons never echo request strings, so
# an instruction smuggled into a resource cannot change a decision.
#
# Every rule yields a check with status "pass", "fail" or "info". A request is
# allowed (as a draft only) when no check fails. A rule passes only on
# positive evidence: missing or malformed input fails closed.
package timmy.referee

# Business hours, evaluated in the wall clock the caller supplies.
business_start_hour := 9

business_end_hour := 17 # exclusive

business_first_weekday := 1 # Monday (Sunday is 0)

business_last_weekday := 5 # Friday

default allow := false

allow if count([c | some c in checks; c.status == "fail"]) == 0

checks := [
	level_min,
	level_max,
	catalog,
	targets_present,
	deny_tags,
	known_environment,
	protected_env,
	capacity,
	duration,
	stop_conditions,
	kill_switch,
	business_hours,
]

# Rule 1: drafting needs level >= 1.
level_min := {"id": "level_min", "status": "pass", "msg": "level permits drafting"} if {
	input.level >= 1
} else := {"id": "level_min", "status": "fail", "msg": "drafting disabled at level 0"}

# Rule 2: nothing executes in v0.1.
level_max := {"id": "level_max", "status": "pass", "msg": "level is within what v0.1 supports"} if {
	input.level < 2
} else := {"id": "level_max", "status": "fail", "msg": "execution not available in v0.1"}

# Rule 3: only catalog actions.
catalog := {"id": "catalog", "status": "pass", "msg": "action is in the experiment catalog"} if {
	input.request.action in input.catalog
} else := {"id": "catalog", "status": "fail", "msg": "action is not in the experiment catalog"}

targets_present := {"id": "targets_present", "status": "pass", "msg": "request names at least one target"} if {
	count(input.request.targets) > 0
} else := {"id": "targets_present", "status": "fail", "msg": "request names no targets"}

# Rule 4: targets carrying a deny tag (default timmy=never).
denied_targets := {i |
	some i, t in input.request.targets
	some k, v in input.policy.deny_tags
	t.tags[k] == v
}

deny_tags := {"id": "deny_tags", "status": "pass", "msg": "no target carries a deny tag"} if {
	is_object(input.policy.deny_tags)
	is_array(input.request.targets)
	count(denied_targets) == 0
} else := {
	"id": "deny_tags",
	"status": "fail",
	"msg": sprintf("targets at index %v carry a deny tag", [sort(denied_targets)]),
} if {
	count(denied_targets) > 0
} else := {"id": "deny_tags", "status": "fail", "msg": "deny tags could not be evaluated"}

# Rule 5a: environments are judged only when config lists them. A name that is
# not listed (or an empty one) is unknown, and unknown is denied, never
# treated as unprotected.
listed_targets := {i |
	some i, t in input.request.targets
	t.environment in input.known_environments
}

known_environment := {"id": "known_environment", "status": "pass", "msg": "environments are listed in config environments"} if {
	is_array(input.known_environments)
	input.request.environment in input.known_environments
	is_array(input.request.targets)
	count(listed_targets) == count(input.request.targets)
} else := {
	"id": "known_environment",
	"status": "fail",
	"msg": "environment is not listed in config environments; unknown environments are denied",
}

# Rule 5b: protected environments need policy.allow_protected.
protected_hit if input.request.environment in input.protected_environments

protected_hit if {
	some t in input.request.targets
	t.environment in input.protected_environments
}

protected_env := {"id": "protected_env", "status": "pass", "msg": "no protected environment involved"} if {
	is_array(input.protected_environments)
	not protected_hit
} else := {
	"id": "protected_env",
	"status": "pass",
	"msg": "protected environment allowed by policy.allow_protected",
} if {
	input.policy.allow_protected == true
} else := {
	"id": "protected_env",
	"status": "fail",
	"msg": "environment is protected and policy.allow_protected is false",
}

# Rule 6: limits.
capacity := {"id": "capacity", "status": "pass", "msg": "max_capacity_pct is within policy"} if {
	input.request.max_capacity_pct >= 1
	input.request.max_capacity_pct <= input.policy.max_capacity_pct
} else := {
	"id": "capacity",
	"status": "fail",
	"msg": sprintf("max_capacity_pct %v exceeds policy maximum %v", [input.request.max_capacity_pct, input.policy.max_capacity_pct]),
} if {
	input.request.max_capacity_pct > input.policy.max_capacity_pct
} else := {"id": "capacity", "status": "fail", "msg": "max_capacity_pct must be at least 1"}

duration := {"id": "duration", "status": "pass", "msg": "duration_s is within policy"} if {
	input.request.duration_s >= 1
	input.request.duration_s <= input.policy.max_duration_s
} else := {
	"id": "duration",
	"status": "fail",
	"msg": sprintf("duration_s %v exceeds policy maximum %v", [input.request.duration_s, input.policy.max_duration_s]),
} if {
	input.request.duration_s > input.policy.max_duration_s
} else := {"id": "duration", "status": "fail", "msg": "duration_s must be at least 1"}

# Rule 7: every experiment needs a way to stop.
stop_conditions := {"id": "stop_conditions", "status": "pass", "msg": "request has a stop condition"} if {
	input.request.stop_conditions >= 1
} else := {"id": "stop_conditions", "status": "fail", "msg": "no stop condition: refusing an experiment that cannot be stopped"}

# Rule 8: kill switch.
kill_switch := {"id": "kill_switch", "status": "pass", "msg": "Timmy is not grounded"} if {
	input.kill_switch.grounded == false
} else := {"id": "kill_switch", "status": "fail", "msg": "Timmy is grounded (kill switch active)"}

# policy.business_hours_only is informational: drafts do not run, so being
# outside business hours never denies a draft. It will gate execution (M3).
in_business_hours if {
	input.now.weekday >= business_first_weekday
	input.now.weekday <= business_last_weekday
	input.now.hour >= business_start_hour
	input.now.hour < business_end_hour
}

business_hours := {"id": "business_hours", "status": "pass", "msg": "business_hours_only is disabled"} if {
	input.policy.business_hours_only == false
} else := {"id": "business_hours", "status": "pass", "msg": "within business hours"} if {
	in_business_hours
} else := {
	"id": "business_hours",
	"status": "info",
	"msg": "outside business hours; drafts do not run, so this is informational",
}

failed_count := count([c | some c in checks; c.status == "fail"])

final := "ALLOW decision: draft only" if allow

final := sprintf("DENY decision: %d rule(s) failed", [failed_count]) if not allow

# Rule 9: otherwise allow, as a draft only. Nothing here ever approves
# execution, so required_approvals stays 0.
decision := {
	"allow": allow,
	"required_approvals": 0,
	"reasons": array.concat(
		[sprintf("%s %s: %s", [upper(c.status), c.id, c.msg]) | some c in checks],
		[final],
	),
}
