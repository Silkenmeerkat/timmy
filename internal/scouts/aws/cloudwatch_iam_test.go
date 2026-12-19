package aws

import (
	"context"
	"errors"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"

	"github.com/Silkenmeerkat/timmy/internal/config"
)

type fakeCW struct {
	pages [][]types.MetricAlarm
	err   error
}

func (f *fakeCW) DescribeAlarms(_ context.Context, in *cloudwatch.DescribeAlarmsInput, _ ...func(*cloudwatch.Options)) (*cloudwatch.DescribeAlarmsOutput, error) {
	i := page(in.NextToken)
	return &cloudwatch.DescribeAlarmsOutput{MetricAlarms: at(f.pages, i), NextToken: next(i, len(f.pages))}, f.err
}

func alarm(name string, dims ...string) types.MetricAlarm {
	a := types.MetricAlarm{AlarmName: awssdk.String(name)}
	for i := 0; i < len(dims); i += 2 {
		a.Dimensions = append(a.Dimensions, types.Dimension{Name: awssdk.String(dims[i]), Value: awssdk.String(dims[i+1])})
	}
	return a
}

func TestCloudWatchAlarmsByDimension(t *testing.T) {
	api := &fakeCW{pages: [][]types.MetricAlarm{
		{alarm("cpu-db", "DBInstanceIdentifier", "db1"), alarm("no-dims")},
		{alarm("disk-db", "DBInstanceIdentifier", "db1"), alarm("lb", "LoadBalancer", "app/x", "AvailabilityZone", "a")},
	}}
	h := newHarness(config.Default())
	if err := collectCloudWatch(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	db, lb, az := "cloudwatch.dimension|cloudwatch:dimension/DBInstanceIdentifier/db1|", "cloudwatch.dimension|cloudwatch:dimension/LoadBalancer/app/x|", "cloudwatch.dimension|cloudwatch:dimension/AvailabilityZone/a|"
	h.assertFacts(t, map[string]any{
		db + "alarms.count": float64(2), db + "alarms.names": []any{"cpu-db", "disk-db"},
		lb + "alarms.count": float64(1), lb + "alarms.names": []any{"lb"},
		az + "alarms.count": float64(1), az + "alarms.names": []any{"lb"},
	})
	if h.facts[0].Resource.Kind != "cloudwatch.dimension" || h.facts[0].Resource.Provider != "aws" {
		t.Errorf("bad ref %+v", h.facts[0].Resource)
	}
	// Deterministic order: resource ids ascending.
	if h.facts[0].Resource.ID > h.facts[len(h.facts)-1].Resource.ID {
		t.Error("facts must be emitted in sorted resource order")
	}
}

func TestCloudWatchDeniedAndError(t *testing.T) {
	h := newHarness(config.Default())
	if err := collectCloudWatch(context.Background(), &fakeCW{err: accessDenied("AccessDenied")}, h.e); err != nil || len(h.gaps()) != 1 {
		t.Errorf("denied: %v %v", err, h.gaps())
	}
	boom := errors.New("boom")
	if err := collectCloudWatch(context.Background(), &fakeCW{err: boom}, h.e); !errors.Is(err, boom) {
		t.Errorf("want boom, got %v", err)
	}
}

type fakeIAM struct {
	summary map[string]int32
	err     error
}

func (f *fakeIAM) GetAccountSummary(context.Context, *iam.GetAccountSummaryInput, ...func(*iam.Options)) (*iam.GetAccountSummaryOutput, error) {
	return &iam.GetAccountSummaryOutput{SummaryMap: f.summary}, f.err
}

func TestIAMRootAccountFacts(t *testing.T) {
	for _, c := range []struct {
		name         string
		keys, mfa    int32
		wantK, wantM bool
	}{{"bad", 1, 0, true, false}, {"good", 0, 1, false, true}} {
		h := newHarness(config.Default())
		h.e.region = ""
		if err := collectIAM(context.Background(), &fakeIAM{summary: map[string]int32{"AccountAccessKeysPresent": c.keys, "AccountMFAEnabled": c.mfa}}, h.e); err != nil {
			t.Fatal(err)
		}
		k := "iam.account|arn:aws:iam::111111111111:root|"
		h.assertFacts(t, map[string]any{k + "root.access_keys_present": c.wantK, k + "root.mfa_enabled": c.wantM})
		if h.facts[0].Resource.Region != "" {
			t.Error("IAM is global: no region")
		}
	}
}

func TestIAMDeniedAndError(t *testing.T) {
	h := newHarness(config.Default())
	if err := collectIAM(context.Background(), &fakeIAM{err: accessDenied("AccessDenied")}, h.e); err != nil || len(h.gaps()) != 1 || len(h.facts) != 0 {
		t.Errorf("denied: %v %v", err, h.gaps())
	}
	boom := errors.New("boom")
	if err := collectIAM(context.Background(), &fakeIAM{err: boom}, h.e); !errors.Is(err, boom) {
		t.Errorf("want boom, got %v", err)
	}
}

// failSecondPageCW serves one page of alarms, then fails.
type failSecondPageCW struct{ first []types.MetricAlarm }

func (f *failSecondPageCW) DescribeAlarms(_ context.Context, in *cloudwatch.DescribeAlarmsInput, _ ...func(*cloudwatch.Options)) (*cloudwatch.DescribeAlarmsOutput, error) {
	if in.NextToken == nil {
		return &cloudwatch.DescribeAlarmsOutput{MetricAlarms: f.first, NextToken: awssdk.String("2")}, nil
	}
	return nil, errors.New("page two failed")
}
