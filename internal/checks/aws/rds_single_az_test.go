package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestRDSSingleAZ(t *testing.T) {
	const k = "multi_az"
	rows := []row{
		{"single AZ", map[string]any{k: false}, nil, "", []string{k}},
		{"multi AZ", map[string]any{k: true}, nil, "", nil},
		{"unknown", map[string]any{"engine": "mysql"}, nil, "", nil},
		{"wrong type", map[string]any{k: "false"}, nil, "", nil},
	}
	runRows(t, "aws.rds.single_az", "rds.db_instance", contracts.SeverityHigh, "ec2.az_outage_sim", rows)
	runRows(t, "aws.rds.single_az", "rds.db_cluster", contracts.SeverityHigh, "ec2.az_outage_sim", rows[:1])
}
