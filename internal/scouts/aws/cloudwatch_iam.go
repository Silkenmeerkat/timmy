package aws

import (
	"context"
	"slices"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/iam"
)

// cloudwatchAPI is the read-only slice of CloudWatch the scout uses.
type cloudwatchAPI interface {
	DescribeAlarms(ctx context.Context, in *cloudwatch.DescribeAlarmsInput, opts ...func(*cloudwatch.Options)) (*cloudwatch.DescribeAlarmsOutput, error)
}

// iamAPI is the read-only slice of IAM the scout uses.
type iamAPI interface {
	GetAccountSummary(ctx context.Context, in *iam.GetAccountSummaryInput, opts ...func(*iam.Options)) (*iam.GetAccountSummaryOutput, error)
}

// collectCloudWatch answers "does resource X have any alarm?": alarms are
// indexed by each (dimension name, value) pair they watch.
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
				id := "cloudwatch:dimension/" + awssdk.ToString(d.Name) + "/" + awssdk.ToString(d.Value)
				byDim[id] = append(byDim[id], awssdk.ToString(a.AlarmName))
			}
		}
	}
	const src = "aws:cloudwatch:DescribeAlarms"
	for _, id := range sortedKeys(byDim) {
		names := byDim[id]
		slices.Sort(names)
		r := e.ref("cloudwatch.dimension", id, nil)
		e.fact(r, "alarms.count", len(names), src)
		e.fact(r, "alarms.names", names, src)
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
