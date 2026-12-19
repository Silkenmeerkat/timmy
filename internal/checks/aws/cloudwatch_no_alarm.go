package aws

import (
	"fmt"
	"strings"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var cloudwatchNoAlarmMeta = contracts.CheckMeta{
	ID:              "aws.cloudwatch.no_alarm",
	Title:           "Resource has no CloudWatch alarm",
	Provider:        "aws",
	ResourceKinds:   []string{"rds.db_instance", "rds.db_cluster", "ec2.autoscaling_group", "elasticache.replication_group"},
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"observability"},
	Docs:            "A database, Auto Scaling group or cache with no alarm fails silently: nobody is paged until users complain. Alarm on at least CPU, storage or capacity, and connections. Only judged when the account has at least one alarm, so a denied or empty alarm listing never causes a finding.",
}

func init() { register(cloudwatchNoAlarmMeta, "", cloudwatchNoAlarm) }

// alarmTarget says how a kind of resource appears in CloudWatch: the dimension
// name its alarms use, the id marker its short name follows, and a fact of the
// resource that is always emitted and so serves as evidence that it exists.
type alarmTarget struct {
	dimension string
	marker    string
	evidence  string
	// nodeDimension, when set, is a second dimension whose values start with
	// "<name>-" for resources whose alarms sit on member nodes.
	nodeDimension string
}

var alarmTargets = map[string]alarmTarget{
	"rds.db_instance":               {dimension: "DBInstanceIdentifier", marker: ":db:", evidence: "backup.retention_days"},
	"rds.db_cluster":                {dimension: "DBClusterIdentifier", marker: ":cluster:", evidence: "backup.retention_days"},
	"ec2.autoscaling_group":         {dimension: "AutoScalingGroupName", marker: "autoScalingGroupName/", evidence: "min_size"},
	"elasticache.replication_group": {dimension: "ReplicationGroupId", marker: ":replicationgroup:", evidence: "automatic_failover", nodeDimension: "CacheClusterId"},
}

const dimensionPrefix = "cloudwatch:dimension/"

func cloudwatchNoAlarm(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	dims := ix.ByKind("cloudwatch.dimension")
	if len(dims) == 0 {
		return hit{}, false
	}
	target := alarmTargets[res.Kind]
	at := strings.LastIndex(res.ID, target.marker)
	if at < 0 {
		return hit{}, false
	}
	name := res.ID[at+len(target.marker):]
	ef, ok := ix.Value(res.ID, target.evidence)
	if !ok {
		return hit{}, false
	}
	own := dimensionPrefix + target.dimension + "/" + name
	nodes := dimensionPrefix + target.nodeDimension + "/" + name + "-"
	for _, d := range dims {
		if d.ID == own || (target.nodeDimension != "" && strings.HasPrefix(d.ID, nodes)) {
			return hit{}, false
		}
	}
	return hit{
		evidence: []string{ef.ID},
		detail:   fmt.Sprintf("No CloudWatch alarm watches %s (%s=%s), although %d other dimensions have alarms.", shortName(res.ID), target.dimension, name, len(dims)),
		blast:    "Failures and saturation of this resource go unnoticed until users report them.",
		remediation: fmt.Sprintf("Add an alarm on the resource, for example:\n\nresource \"aws_cloudwatch_metric_alarm\" \"main\" {\n  alarm_name          = \"%s-alarm\"\n  namespace           = %q\n  metric_name         = \"CPUUtilization\"\n  dimensions          = { %s = %q }\n  comparison_operator = \"GreaterThanThreshold\"\n  threshold           = 80\n  evaluation_periods  = 3\n  period              = 300\n  statistic           = \"Average\"\n}",
			name, alarmNamespace(res.Kind), target.dimension, name),
	}, true
}

// alarmNamespace is the CloudWatch namespace of a resource kind's metrics.
func alarmNamespace(kind string) string {
	if strings.HasPrefix(kind, "rds.") {
		return "AWS/RDS"
	}
	if strings.HasPrefix(kind, "ec2.") {
		return "AWS/EC2"
	}
	return "AWS/ElastiCache"
}
