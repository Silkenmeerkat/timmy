package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var cloudwatchNoAlarmMeta = contracts.CheckMeta{
	ID:              "aws.cloudwatch.no_alarm",
	Title:           "Resource has no CloudWatch alarm",
	Provider:        "aws",
	ResourceKinds:   []string{"rds.db_instance", "rds.db_cluster", "ec2.autoscaling_group", "elasticache.replication_group"},
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"observability"},
	Docs:            "A database, Auto Scaling group or cache with no alarm fails silently: nobody is paged until users complain. Alarm on at least CPU, storage or capacity, and connections. Judged from the alarms.count fact, which the scout only emits when it could list the account's alarms, so a denied listing never causes a finding.",
}

func init() { register(cloudwatchNoAlarmMeta, "", cloudwatchNoAlarm) }

// alarmDimensions names, per kind of resource, the CloudWatch dimension its
// alarms use and the namespace of its metrics, for the remediation snippet.
var alarmDimensions = map[string]struct{ dimension, namespace string }{
	"rds.db_instance":               {"DBInstanceIdentifier", "AWS/RDS"},
	"rds.db_cluster":                {"DBClusterIdentifier", "AWS/RDS"},
	"ec2.autoscaling_group":         {"AutoScalingGroupName", "AWS/EC2"},
	"elasticache.replication_group": {"ReplicationGroupId", "AWS/ElastiCache"},
}

func cloudwatchNoAlarm(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, n, ok := intOf(ix, res, "alarms.count")
	if !ok || n != 0 {
		return hit{}, false
	}
	name, target := shortName(res.ID), alarmDimensions[res.Kind]
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("No CloudWatch alarm watches %s (%s=%s).", name, target.dimension, name),
		blast:    "Failures and saturation of this resource go unnoticed until users report them.",
		remediation: fmt.Sprintf("Add an alarm on the resource, for example:\n\nresource \"aws_cloudwatch_metric_alarm\" \"main\" {\n  alarm_name          = \"%s-alarm\"\n  namespace           = %q\n  metric_name         = \"CPUUtilization\"\n  dimensions          = { %s = %q }\n  comparison_operator = \"GreaterThanThreshold\"\n  threshold           = 80\n  evaluation_periods  = 3\n  period              = 300\n  statistic           = \"Average\"\n}",
			name, target.namespace, target.dimension, name),
	}, true
}
