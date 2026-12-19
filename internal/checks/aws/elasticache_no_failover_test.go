package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestElastiCacheNoFailover(t *testing.T) {
	const k = "automatic_failover"
	runRows(t, "aws.elasticache.no_failover", "elasticache.replication_group", contracts.SeverityMedium, "elasticache.failover", []row{
		{"failover off", map[string]any{k: false}, nil, "", []string{k}},
		{"failover on", map[string]any{k: true}, nil, "", nil},
		{"unknown", map[string]any{"num_nodes": 1}, nil, "", nil},
		{"wrong type", map[string]any{k: "disabled"}, nil, "", nil},
	})
}
