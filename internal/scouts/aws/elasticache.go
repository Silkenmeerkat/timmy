package aws

import (
	"context"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/elasticache/types"
)

// elasticacheAPI is the read-only slice of the ElastiCache API the scout uses.
type elasticacheAPI interface {
	DescribeReplicationGroups(ctx context.Context, in *elasticache.DescribeReplicationGroupsInput, opts ...func(*elasticache.Options)) (*elasticache.DescribeReplicationGroupsOutput, error)
}

func collectElastiCache(ctx context.Context, api elasticacheAPI, e *emitter) error {
	const src = "aws:elasticache:DescribeReplicationGroups"
	p := elasticache.NewDescribeReplicationGroupsPaginator(api, &elasticache.DescribeReplicationGroupsInput{})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return e.fail("elasticache", "DescribeReplicationGroups", err)
		}
		for _, g := range out.ReplicationGroups {
			r := e.ref("elasticache.replication_group", awssdk.ToString(g.ARN), nil)
			e.fact(r, "num_nodes", len(g.MemberClusters), src)
			e.fact(r, "automatic_failover", g.AutomaticFailover == types.AutomaticFailoverStatusEnabled || g.AutomaticFailover == types.AutomaticFailoverStatusEnabling, src)
			e.fact(r, "multi_az", g.MultiAZ == types.MultiAZStatusEnabled, src)
			e.alarmCount(r, "ReplicationGroupId", awssdk.ToString(g.ReplicationGroupId), "CacheClusterId")
		}
	}
	return nil
}
