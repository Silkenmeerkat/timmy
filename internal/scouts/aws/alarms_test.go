package aws

import (
	"context"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	astypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	ectypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

	"github.com/Silkenmeerkat/timmy/internal/config"
)

// alarmed returns a harness whose emitter has already listed these alarms, the
// way the scout does before it collects the resources.
func alarmed(t *testing.T, alarms ...cwtypes.MetricAlarm) *harness {
	t.Helper()
	h := newHarness(config.Default())
	if err := collectCloudWatch(context.Background(), &fakeCW{pages: [][]cwtypes.MetricAlarm{alarms}}, h.e); err != nil {
		t.Fatal(err)
	}
	h.facts = nil
	return h
}

const alarmSrc = "aws:cloudwatch:DescribeAlarms"

func TestRDSAlarmCounts(t *testing.T) {
	h := alarmed(t,
		alarm("cpu", "DBInstanceIdentifier", "good"),
		alarm("disk", "DBInstanceIdentifier", "good"),
		alarm("cluster-cpu", "DBClusterIdentifier", "aurora"),
		alarm("other", "DBInstanceIdentifier", "someone-else"),
	)
	api := &fakeRDS{
		instances:        [][]rdstypes.DBInstance{{goodInstance(), badInstance()}},
		clusterPages:     [][]rdstypes.DBCluster{{{DBClusterArn: awssdk.String(rdsCluster), DBClusterIdentifier: awssdk.String("aurora")}}},
		snapshots:        [][]rdstypes.DBSnapshot{{}},
		clusterSnapshots: [][]rdstypes.DBClusterSnapshot{{}},
	}
	if err := collectRDS(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	v := h.values()
	for key, want := range map[string]float64{
		"rds.db_instance|" + rdsGood + "|alarms.count":   2,
		"rds.db_instance|" + rdsBad + "|alarms.count":    0,
		"rds.db_cluster|" + rdsCluster + "|alarms.count": 1,
	} {
		if v[key] != want {
			t.Errorf("%s = %v, want %v", key, v[key], want)
		}
	}
	for _, f := range h.facts {
		if f.Key == "alarms.count" && f.Source != alarmSrc {
			t.Errorf("source = %q", f.Source)
		}
	}
}

func TestASGAlarmCountsAndLoadBalancers(t *testing.T) {
	h := alarmed(t, alarm("a", "AutoScalingGroupName", "web"), alarm("b", "AutoScalingGroupName", "web", "Other", "x"), alarm("c", "AutoScalingGroupName", "webby"))
	api := &fakeASG{pages: [][]astypes.AutoScalingGroup{{
		{AutoScalingGroupARN: awssdk.String(asgWeb), AutoScalingGroupName: awssdk.String("web"), LoadBalancerNames: []string{"classic"}},
		{AutoScalingGroupARN: awssdk.String(asgOne), AutoScalingGroupName: awssdk.String("one")},
	}}}
	if err := collectASG(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	v := h.values()
	if v["ec2.autoscaling_group|"+asgWeb+"|alarms.count"] != float64(2) || v["ec2.autoscaling_group|"+asgOne+"|alarms.count"] != float64(0) {
		t.Errorf("alarm counts wrong: %v", v)
	}
	if v["ec2.autoscaling_group|"+asgWeb+"|load_balancer.attached"] != true {
		t.Error("classic load balancer names must count as attached")
	}
}

func TestElastiCacheAlarmCountsIncludeNodeAlarms(t *testing.T) {
	h := alarmed(t,
		alarm("group", "ReplicationGroupId", "cache"),
		alarm("node1", "CacheClusterId", "cache-001"),
		alarm("node2", "CacheClusterId", "cache-002"),
		alarm("both", "ReplicationGroupId", "cache", "CacheClusterId", "cache-001"),
		alarm("neighbour", "CacheClusterId", "cache2-001"),
	)
	api := &fakeCache{pages: [][]ectypes.ReplicationGroup{{
		{ARN: awssdk.String("arn:cache"), ReplicationGroupId: awssdk.String("cache")},
		{ARN: awssdk.String("arn:quiet"), ReplicationGroupId: awssdk.String("quiet")},
	}}}
	if err := collectElastiCache(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	v := h.values()
	if got := v["elasticache.replication_group|arn:cache|alarms.count"]; got != float64(4) {
		t.Errorf("distinct alarms on group and nodes = %v, want 4", got)
	}
	if got := v["elasticache.replication_group|arn:quiet|alarms.count"]; got != float64(0) {
		t.Errorf("quiet group = %v, want 0", got)
	}
}

func TestNoAlarmCountsWhenTheAlarmListingFailed(t *testing.T) {
	for name, err := range map[string]error{"denied": accessDenied("AccessDenied")} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(config.Default())
			if e := collectCloudWatch(context.Background(), &fakeCW{err: err}, h.e); e != nil {
				t.Fatal(e)
			}
			_ = collectASG(context.Background(), &fakeASG{pages: [][]astypes.AutoScalingGroup{{{AutoScalingGroupARN: awssdk.String(asgWeb), AutoScalingGroupName: awssdk.String("web")}}}}, h.e)
			_ = collectRDS(context.Background(), &fakeRDS{instances: [][]rdstypes.DBInstance{{goodInstance()}}, clusterPages: [][]rdstypes.DBCluster{{}}, snapshots: [][]rdstypes.DBSnapshot{{}}, clusterSnapshots: [][]rdstypes.DBClusterSnapshot{{}}}, h.e)
			_ = collectElastiCache(context.Background(), &fakeCache{pages: [][]ectypes.ReplicationGroup{{{ARN: awssdk.String("arn:rg")}}}}, h.e)
			if len(h.facts) == 0 {
				t.Fatal("collectors emitted nothing at all")
			}
			for _, f := range h.facts {
				if f.Key == "alarms.count" {
					t.Errorf("%s emitted alarms.count without a successful alarm listing", f.Resource.Kind)
				}
			}
		})
	}
}

func TestAlarmListingFailureAfterAPageLeavesCountsUnknown(t *testing.T) {
	h := newHarness(config.Default())
	api := &failSecondPageCW{first: []cwtypes.MetricAlarm{alarm("a", "AutoScalingGroupName", "web")}}
	if err := collectCloudWatch(context.Background(), api, h.e); err == nil {
		t.Fatal("want the page error")
	}
	_ = collectASG(context.Background(), &fakeASG{pages: [][]astypes.AutoScalingGroup{{{AutoScalingGroupARN: awssdk.String(asgWeb), AutoScalingGroupName: awssdk.String("web")}}}}, h.e)
	for _, f := range h.facts {
		if f.Key == "alarms.count" && f.Resource.Kind == "ec2.autoscaling_group" {
			t.Error("a half-read alarm listing must not produce counts")
		}
	}
}
