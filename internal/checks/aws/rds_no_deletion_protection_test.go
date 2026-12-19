package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestRDSNoDeletionProtection(t *testing.T) {
	const k = "deletion_protection"
	rows := []row{
		{"unprotected", map[string]any{k: false}, nil, "", []string{k}},
		{"protected", map[string]any{k: true}, nil, "", nil},
		{"unknown", map[string]any{"engine": "mysql"}, nil, "", nil},
		{"wrong type", map[string]any{k: 0}, nil, "", nil},
	}
	runRows(t, "aws.rds.no_deletion_protection", "rds.db_instance", contracts.SeverityHigh, "", rows)
	runRows(t, "aws.rds.no_deletion_protection", "rds.db_cluster", contracts.SeverityHigh, "", rows[:1])
}
