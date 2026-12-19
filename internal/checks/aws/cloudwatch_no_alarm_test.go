package aws

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestCloudWatchNoAlarm(t *testing.T) {
	const k = "alarms.count"
	for _, kind := range []string{"rds.db_instance", "rds.db_cluster", "ec2.autoscaling_group", "elasticache.replication_group"} {
		t.Run(kind, func(t *testing.T) {
			runRows(t, "aws.cloudwatch.no_alarm", kind, contracts.SeverityHigh, "", []row{
				{"no alarm watches it", map[string]any{k: 0}, nil, "", []string{k}},
				{"one alarm", map[string]any{k: 1}, nil, "", nil},
				{"several alarms", map[string]any{k: 7}, nil, "", nil},
				{"negative count is not zero", map[string]any{k: -1}, nil, "", nil},
				{"count unknown (alarm listing failed)", map[string]any{"engine": "x"}, nil, "", nil},
				{"count null", map[string]any{k: nil}, nil, "", nil},
				{"count of the wrong type", map[string]any{k: "0"}, nil, "", nil},
			})
		})
	}
}

func TestCloudWatchNoAlarmRemediationNamesTheResource(t *testing.T) {
	for kind, want := range map[string][]string{
		"rds.db_instance":               {`"AWS/RDS"`, `DBInstanceIdentifier = "orders"`},
		"rds.db_cluster":                {`"AWS/RDS"`, `DBClusterIdentifier = "orders"`},
		"ec2.autoscaling_group":         {`"AWS/EC2"`, `AutoScalingGroupName = "orders"`},
		"elasticache.replication_group": {`"AWS/ElastiCache"`, `ReplicationGroupId = "orders"`},
	} {
		r := ref(kind, "arn:aws:x:us-east-1:1:thing:orders")
		got := run(t, "aws.cloudwatch.no_alarm", facts(t, r, map[string]any{"alarms.count": 0})...)
		if len(got) != 1 {
			t.Fatalf("%s: got %+v", kind, got)
		}
		for _, w := range want {
			if !strings.Contains(got[0].Remediation, w) {
				t.Errorf("%s: remediation lacks %s:\n%s", kind, w, got[0].Remediation)
			}
		}
		if !strings.Contains(got[0].Detail, "orders") {
			t.Errorf("%s: detail = %q", kind, got[0].Detail)
		}
	}
}
