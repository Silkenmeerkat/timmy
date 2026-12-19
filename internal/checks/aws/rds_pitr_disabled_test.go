package aws

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestRDSPITRDisabled(t *testing.T) {
	const k = "backup.retention_days"
	runRows(t, "aws.rds.pitr_disabled", "rds.db_instance", contracts.SeverityCritical, "", []row{
		{"zero retention disables point in time recovery", map[string]any{k: 0}, nil, "", []string{k}},
		{"one day keeps it enabled", map[string]any{k: 1}, nil, "", nil},
		{"unknown is no finding", map[string]any{"engine": "mysql"}, nil, "", nil},
		{"null is no finding", map[string]any{k: nil}, nil, "", nil},
	})
}

func TestRDSPITRDisabledIsPlainSpoken(t *testing.T) {
	r := ref("rds.db_instance", "arn:aws:rds:us-east-1:1:db:orders")
	got := run(t, "aws.rds.pitr_disabled", fact(t, r, "backup.retention_days", 0))
	if len(got) != 1 || !strings.Contains(got[0].Remediation, `identifier              = "orders"`) {
		t.Fatalf("remediation should carry a Terraform snippet naming the db: %+v", got)
	}
}
