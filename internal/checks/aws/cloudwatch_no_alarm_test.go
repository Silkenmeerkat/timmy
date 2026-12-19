package aws

import (
	"slices"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func dim(t *testing.T, name, value string) []contracts.Fact {
	t.Helper()
	r := ref("cloudwatch.dimension", "cloudwatch:dimension/"+name+"/"+value)
	return facts(t, r, map[string]any{"alarms.count": 1, "alarms.names": []string{"a"}})
}

func TestCloudWatchNoAlarm(t *testing.T) {
	db := ref("rds.db_instance", "arn:aws:rds:us-east-1:1:db:orders")
	cluster := ref("rds.db_cluster", "arn:aws:rds:us-east-1:1:cluster:aurora")
	asg := ref("ec2.autoscaling_group", "arn:aws:autoscaling:us-east-1:1:autoScalingGroup:uuid:autoScalingGroupName/web")
	cache := ref("elasticache.replication_group", "arn:aws:elasticache:us-east-1:1:replicationgroup:cache")
	build := func(alarmed ...[]contracts.Fact) []contracts.Fact {
		fs := append(facts(t, db, map[string]any{"backup.retention_days": 7}), facts(t, cluster, map[string]any{"backup.retention_days": 7})...)
		fs = append(fs, facts(t, asg, map[string]any{"min_size": 2})...)
		fs = append(fs, facts(t, cache, map[string]any{"automatic_failover": true})...)
		for _, a := range alarmed {
			fs = append(fs, a...)
		}
		return fs
	}
	cases := []struct {
		name    string
		alarmed [][]contracts.Fact
		want    []string // resource ids flagged
	}{
		{"every resource alarmed", [][]contracts.Fact{dim(t, "DBInstanceIdentifier", "orders"), dim(t, "DBClusterIdentifier", "aurora"), dim(t, "AutoScalingGroupName", "web"), dim(t, "ReplicationGroupId", "cache")}, nil},
		{"only the database alarmed", [][]contracts.Fact{dim(t, "DBInstanceIdentifier", "orders")}, []string{asg.ID, cache.ID, cluster.ID}},
		{"cache covered through a member node", [][]contracts.Fact{dim(t, "CacheClusterId", "cache-001"), dim(t, "DBInstanceIdentifier", "orders"), dim(t, "DBClusterIdentifier", "aurora"), dim(t, "AutoScalingGroupName", "web")}, nil},
		{"a node of another group does not count", [][]contracts.Fact{dim(t, "CacheClusterId", "cache2-001"), dim(t, "DBInstanceIdentifier", "orders"), dim(t, "DBClusterIdentifier", "aurora"), dim(t, "AutoScalingGroupName", "web")}, []string{cache.ID}},
		{"alarms on unrelated dimensions only", [][]contracts.Fact{dim(t, "InstanceId", "i-1")}, []string{asg.ID, cache.ID, cluster.ID, db.ID}},
		{"same value, wrong dimension name", [][]contracts.Fact{dim(t, "QueueName", "orders"), dim(t, "InstanceId", "i-1")}, []string{asg.ID, cache.ID, cluster.ID, db.ID}},
		{"no alarms listed at all is unknown", nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := run(t, "aws.cloudwatch.no_alarm", build(c.alarmed...)...)
			want := slices.Clone(c.want)
			slices.Sort(want)
			if !slices.Equal(resourceIDs(got), want) {
				t.Fatalf("flagged %v, want %v", resourceIDs(got), want)
			}
			for _, f := range got {
				if f.Severity != contracts.SeverityHigh || len(f.Evidence) != 1 || f.Detail == "" || f.BlastRadius == "" || f.Remediation == "" {
					t.Errorf("finding = %+v", f)
				}
			}
		})
	}
}

func TestCloudWatchNoAlarmCitesTheResourceFact(t *testing.T) {
	db := ref("rds.db_instance", "arn:aws:rds:us-east-1:1:db:orders")
	fs := append(facts(t, db, map[string]any{"backup.retention_days": 7}), dim(t, "InstanceId", "i-1")...)
	got := run(t, "aws.cloudwatch.no_alarm", fs...)
	if len(got) != 1 || got[0].Evidence[0] != contracts.FactID(db.ID, "backup.retention_days") {
		t.Fatalf("got %+v", got)
	}
}

func TestCloudWatchNoAlarmSkipsResourcesWithoutEvidenceOrUnparseableIDs(t *testing.T) {
	// A DB with no facts at all cannot exist in an index; an ASG whose id has no
	// name part, and a DB with no evidence fact, are skipped rather than guessed.
	odd := ref("ec2.autoscaling_group", "weird-id")
	noEv := ref("rds.db_instance", "arn:aws:rds:us-east-1:1:db:noev")
	fs := append(facts(t, odd, map[string]any{"min_size": 2}), facts(t, noEv, map[string]any{"engine": "mysql"})...)
	fs = append(fs, dim(t, "InstanceId", "i-1")...)
	if got := run(t, "aws.cloudwatch.no_alarm", fs...); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestCloudWatchNoAlarmNameMayStartTheID(t *testing.T) {
	asg := ref("ec2.autoscaling_group", "autoScalingGroupName/web")
	fs := append(facts(t, asg, map[string]any{"min_size": 2}), dim(t, "InstanceId", "i-1")...)
	if got := run(t, "aws.cloudwatch.no_alarm", fs...); len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
}
