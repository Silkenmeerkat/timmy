package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestRDSNoReadReplica(t *testing.T) {
	const k = "read_replicas.count"
	runRows(t, "aws.rds.no_read_replica", "rds.db_instance", contracts.SeverityMedium, "rds.failover", []row{
		{"prod without replicas", map[string]any{k: 0}, nil, "prod", []string{k}},
		{"production spelled out, any case", map[string]any{k: 0}, nil, "Production", []string{k}},
		{"prod with a replica", map[string]any{k: 1}, nil, "prod", nil},
		{"staging without replicas", map[string]any{k: 0}, nil, "staging", nil},
		{"no environment at all", map[string]any{k: 0}, nil, "", nil},
		{"unknown replica count", map[string]any{"engine": "mysql"}, nil, "prod", nil},
		{"null replica count", map[string]any{k: nil}, nil, "prod", nil},
	})
}
