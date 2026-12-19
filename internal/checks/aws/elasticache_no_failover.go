package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var elasticacheNoFailoverMeta = contracts.CheckMeta{
	ID:              "aws.elasticache.no_failover",
	Title:           "ElastiCache has no automatic failover",
	Provider:        "aws",
	ResourceKinds:   []string{"elasticache.replication_group"},
	DefaultSeverity: contracts.SeverityMedium,
	Tags:            []string{"availability"},
	Docs:            "Without automatic failover a lost primary node is not replaced by a replica until someone intervenes. Enable it and run at least one replica.",
}

func init() { register(elasticacheNoFailoverMeta, "elasticache.failover", elasticacheNoFailover) }

func elasticacheNoFailover(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, on, ok := boolOf(ix, res, "automatic_failover")
	if !ok || on {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("Replication group %s has automatic failover disabled.", shortName(res.ID)),
		blast:    "If the primary node fails, the cache is unavailable until it is replaced or promoted by hand.",
		remediation: fmt.Sprintf("Enable automatic failover with a replica:\n\nresource \"aws_elasticache_replication_group\" \"main\" {\n  replication_group_id       = %q\n  automatic_failover_enabled = true\n  multi_az_enabled           = true\n  num_cache_clusters         = 2\n}",
			shortName(res.ID)),
		terraform: atAddress(res, "automatic_failover_enabled = true", "multi_az_enabled = true", "num_cache_clusters = 2"),
	}, true
}
