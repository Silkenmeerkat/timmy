package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestASGSingleAZ(t *testing.T) {
	const k = "azs"
	runRows(t, "aws.asg.single_az", "ec2.autoscaling_group", contracts.SeverityHigh, "ec2.az_outage_sim", []row{
		{"one zone", map[string]any{k: []string{"us-east-1a"}}, nil, "", []string{k}},
		{"two zones", map[string]any{k: []string{"us-east-1a", "us-east-1b"}}, nil, "", nil},
		{"no zones listed is unknown, not single", map[string]any{k: []string{}}, nil, "", nil},
		{"unknown", map[string]any{"min_size": 2}, nil, "", nil},
		{"wrong type", map[string]any{k: "us-east-1a"}, nil, "", nil},
	})
}
