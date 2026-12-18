package aws

import (
	"context"
	"errors"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/elasticache/types"

	"github.com/Silkenmeerkat/timmy/internal/config"
)

type fakeCache struct {
	pages [][]types.ReplicationGroup
	err   error
}

func (f *fakeCache) DescribeReplicationGroups(_ context.Context, in *elasticache.DescribeReplicationGroupsInput, _ ...func(*elasticache.Options)) (*elasticache.DescribeReplicationGroupsOutput, error) {
	i := page(in.Marker)
	return &elasticache.DescribeReplicationGroupsOutput{ReplicationGroups: at(f.pages, i), Marker: next(i, len(f.pages))}, f.err
}

func TestElastiCacheReplicationGroups(t *testing.T) {
	api := &fakeCache{pages: [][]types.ReplicationGroup{
		{{ARN: awssdk.String("arn:good"), MemberClusters: []string{"a", "b", "c"}, AutomaticFailover: types.AutomaticFailoverStatusEnabled, MultiAZ: types.MultiAZStatusEnabled}},
		{{ARN: awssdk.String("arn:enabling"), MemberClusters: []string{"a", "b"}, AutomaticFailover: types.AutomaticFailoverStatusEnabling, MultiAZ: types.MultiAZStatusDisabled}},
		{{ARN: awssdk.String("arn:bad"), MemberClusters: []string{"a"}, AutomaticFailover: types.AutomaticFailoverStatusDisabled, MultiAZ: types.MultiAZStatusDisabled}},
	}}
	h := newHarness(config.Default())
	if err := collectElastiCache(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	k := "elasticache.replication_group|"
	h.assertFacts(t, map[string]any{
		k + "arn:good|num_nodes": float64(3), k + "arn:good|automatic_failover": true, k + "arn:good|multi_az": true,
		k + "arn:enabling|num_nodes": float64(2), k + "arn:enabling|automatic_failover": true, k + "arn:enabling|multi_az": false,
		k + "arn:bad|num_nodes": float64(1), k + "arn:bad|automatic_failover": false, k + "arn:bad|multi_az": false,
	})
	if h.facts[0].Source != "aws:elasticache:DescribeReplicationGroups" {
		t.Errorf("source %q", h.facts[0].Source)
	}
}

func TestElastiCacheDeniedAndError(t *testing.T) {
	h := newHarness(config.Default())
	if err := collectElastiCache(context.Background(), &fakeCache{err: accessDenied("AccessDenied")}, h.e); err != nil || len(h.gaps()) != 1 {
		t.Errorf("denied: %v %v", err, h.gaps())
	}
	boom := errors.New("boom")
	if err := collectElastiCache(context.Background(), &fakeCache{err: boom}, h.e); !errors.Is(err, boom) {
		t.Errorf("want boom, got %v", err)
	}
}
