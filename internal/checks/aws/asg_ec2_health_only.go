package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var asgEC2HealthOnlyMeta = contracts.CheckMeta{
	ID:              "aws.asg.ec2_health_only",
	Title:           "Auto Scaling group behind a load balancer ignores its health checks",
	Provider:        "aws",
	ResourceKinds:   []string{"ec2.autoscaling_group"},
	DefaultSeverity: contracts.SeverityMedium,
	Tags:            []string{"availability", "observability"},
	Docs:            "EC2 health checks only notice dead hosts. Behind a load balancer, switch the group to ELB health checks so instances that fail to serve traffic are replaced. Needs the load_balancer.attached fact.",
}

func init() { register(asgEC2HealthOnlyMeta, "ec2.terminate_one", asgEC2HealthOnly) }

func asgEC2HealthOnly(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	hf, kind, ok := strOf(ix, res, "health_check_type")
	if !ok || kind != "EC2" {
		return hit{}, false
	}
	lf, behindLB, ok := boolOf(ix, res, "load_balancer.attached")
	if !ok || !behindLB {
		return hit{}, false
	}
	return hit{
		evidence: []string{hf.ID, lf.ID},
		detail:   fmt.Sprintf("Auto Scaling group %s sits behind a load balancer but only uses EC2 health checks.", shortName(res.ID)),
		blast:    "An instance that is running but failing requests stays in service and keeps receiving traffic.",
		remediation: fmt.Sprintf("Use load balancer health checks:\n\nresource \"aws_autoscaling_group\" \"main\" {\n  name                      = %q\n  health_check_type         = \"ELB\"\n  health_check_grace_period = 300\n}",
			shortName(res.ID)),
		terraform: atAddress(res, `health_check_type = "ELB"`, "health_check_grace_period = 300"),
	}, true
}
