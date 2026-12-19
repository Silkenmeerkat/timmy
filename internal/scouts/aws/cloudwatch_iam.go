package aws

import (
	"context"
	"slices"
	"strings"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/iam"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// cloudwatchAPI is the read-only slice of CloudWatch the scout uses.
type cloudwatchAPI interface {
	DescribeAlarms(ctx context.Context, in *cloudwatch.DescribeAlarmsInput, opts ...func(*cloudwatch.Options)) (*cloudwatch.DescribeAlarmsOutput, error)
}

// iamAPI is the read-only slice of IAM the scout uses.
type iamAPI interface {
	GetAccountSummary(ctx context.Context, in *iam.GetAccountSummaryInput, opts ...func(*iam.Options)) (*iam.GetAccountSummaryOutput, error)
}

// alarmIndex answers "which alarms watch resource X?": alarm names are indexed
// by each (dimension name, value) pair the alarm watches.
type alarmIndex struct {
	byDim map[string][]string
}

const dimensionPrefix = "cloudwatch:dimension/"

func dimensionID(name, value string) string { return dimensionPrefix + name + "/" + value }

// count is the number of distinct alarms on dimension=value. When nodeDim is
// set, alarms on member nodes (values starting "<value>-") count too.
func (a *alarmIndex) count(dim, value, nodeDim string) int {
	seen := map[string]bool{}
	own, nodes := dimensionID(dim, value), dimensionID(nodeDim, value+"-")
	for id, names := range a.byDim {
		if id == own || (nodeDim != "" && strings.HasPrefix(id, nodes)) {
			for _, n := range names {
				seen[n] = true
			}
		}
	}
	return len(seen)
}

// alarmCount emits alarms.count for r, only when the alarm listing succeeded.
func (e *emitter) alarmCount(r contracts.ResourceRef, dim, value, nodeDim string) {
	if e.alarms == nil {
		return
	}
	e.fact(r, "alarms.count", e.alarms.count(dim, value, nodeDim), alarmSource)
}

const alarmSource = "aws:cloudwatch:DescribeAlarms"

// collectCloudWatch lists the alarms, emits one Fact pair per watched
// dimension and remembers the listing for the collectors that run after it.
func collectCloudWatch(ctx context.Context, api cloudwatchAPI, e *emitter) error {
	byDim := map[string][]string{}
	p := cloudwatch.NewDescribeAlarmsPaginator(api, &cloudwatch.DescribeAlarmsInput{})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return e.fail("cloudwatch", "DescribeAlarms", err)
		}
		for _, a := range out.MetricAlarms {
			for _, d := range a.Dimensions {
				id := dimensionID(awssdk.ToString(d.Name), awssdk.ToString(d.Value))
				byDim[id] = append(byDim[id], awssdk.ToString(a.AlarmName))
			}
		}
	}
	e.alarms = &alarmIndex{byDim: byDim}
	for _, id := range sortedKeys(byDim) {
		names := byDim[id]
		slices.Sort(names)
		r := e.ref("cloudwatch.dimension", id, nil)
		e.fact(r, "alarms.count", len(names), alarmSource)
		e.fact(r, "alarms.names", names, alarmSource)
	}
	return nil
}

func collectIAM(ctx context.Context, api iamAPI, e *emitter) error {
	out, err := api.GetAccountSummary(ctx, &iam.GetAccountSummaryInput{})
	if err != nil {
		return e.fail("iam", "GetAccountSummary", err)
	}
	r := e.ref("iam.account", "arn:aws:iam::"+e.account+":root", nil)
	const src = "aws:iam:GetAccountSummary"
	e.fact(r, "root.access_keys_present", out.SummaryMap["AccountAccessKeysPresent"] != 0, src)
	e.fact(r, "root.mfa_enabled", out.SummaryMap["AccountMFAEnabled"] != 0, src)
	return nil
}
