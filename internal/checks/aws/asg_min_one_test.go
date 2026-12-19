package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestASGMinOne(t *testing.T) {
	const k = "min_size"
	runRows(t, "aws.asg.min_one", "ec2.autoscaling_group", contracts.SeverityHigh, "ec2.terminate_one", []row{
		{"min zero", map[string]any{k: 0}, nil, "", []string{k}},
		{"min one", map[string]any{k: 1}, nil, "", []string{k}},
		{"min two", map[string]any{k: 2}, nil, "", nil},
		{"unknown", map[string]any{"max_size": 4}, nil, "", nil},
		{"wrong type", map[string]any{k: "1"}, nil, "", nil},
	})
}
