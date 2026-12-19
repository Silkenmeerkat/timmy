package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestASGEC2HealthOnly(t *testing.T) {
	const h, lb = "health_check_type", "load_balancer.attached"
	runRows(t, "aws.asg.ec2_health_only", "ec2.autoscaling_group", contracts.SeverityMedium, "ec2.terminate_one", []row{
		{"EC2 health behind a load balancer", map[string]any{h: "EC2", lb: true}, nil, "", []string{h, lb}},
		{"ELB health behind a load balancer", map[string]any{h: "ELB", lb: true}, nil, "", nil},
		{"EC2 health without a load balancer", map[string]any{h: "EC2", lb: false}, nil, "", nil},
		{"load balancer unknown (scout does not emit it yet)", map[string]any{h: "EC2"}, nil, "", nil},
		{"health type unknown", map[string]any{lb: true}, nil, "", nil},
		{"wrong types", map[string]any{h: 1, lb: "yes"}, nil, "", nil},
	})
}
