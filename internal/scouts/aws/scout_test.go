package aws

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
	astypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	bktypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ectypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	cptypes "github.com/aws/aws-sdk-go-v2/service/s3control/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

type fakeSTS struct {
	account string
	err     error
}

func (f fakeSTS) GetCallerIdentity(context.Context, *sts.GetCallerIdentityInput, ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	return &sts.GetCallerIdentityOutput{Account: awssdk.String(f.account)}, f.err
}

type fakeEC2 struct {
	*fakeInstances
	*fakeEBS
	*fakeNet
}

// fullClients is a small, healthy account with at least one resource of every kind.
func fullClients() *clients {
	t1 := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	exp := testNow.Add(48 * time.Hour)
	return &clients{
		sts: fakeSTS{account: "111111111111"},
		rds: &fakeRDS{
			instances:        [][]rdstypes.DBInstance{{goodInstance()}},
			clusterPages:     [][]rdstypes.DBCluster{{{DBClusterArn: awssdk.String(rdsCluster), DBClusterIdentifier: awssdk.String("aurora")}}},
			snapshots:        [][]rdstypes.DBSnapshot{{{DBInstanceIdentifier: awssdk.String("good"), SnapshotCreateTime: &t1}}},
			clusterSnapshots: [][]rdstypes.DBClusterSnapshot{{}},
		},
		s3: &fakeS3{
			buckets:    [][]s3types.Bucket{{bucket("b")}},
			versioning: map[string]*s3.GetBucketVersioningOutput{"b": {Status: s3types.BucketVersioningStatusEnabled}},
			pab:        map[string]*s3types.PublicAccessBlockConfiguration{"b": allBlocked()},
		},
		s3control: &fakeS3Control{cfg: &cptypes.PublicAccessBlockConfiguration{}},
		asg: &fakeASG{pages: [][]astypes.AutoScalingGroup{{{
			AutoScalingGroupARN: awssdk.String(asgWeb), AutoScalingGroupName: awssdk.String("web"), AvailabilityZones: []string{"eu-west-1a"},
		}}}},
		ec2: fakeEC2{
			&fakeInstances{pages: [][]ec2types.Reservation{{{Instances: []ec2types.Instance{{InstanceId: awssdk.String("i-1")}}}}}},
			&fakeEBS{volumes: [][]ec2types.Volume{{vol("vol-a", true)}}},
			&fakeNet{
				vpcs:    [][]ec2types.Vpc{{{VpcId: awssdk.String("vpc-1")}}},
				subnets: [][]ec2types.Subnet{{subnet("s1", "vpc-1", "eu-west-1a")}},
				nats:    [][]ec2types.NatGateway{{nat("nat-1", "vpc-1", "s1", ec2types.NatGatewayStateAvailable)}},
			},
		},
		backup:      &fakeBackup{plans: [][]bktypes.BackupPlansListMember{{}}},
		elasticache: &fakeCache{pages: [][]ectypes.ReplicationGroup{{{ARN: awssdk.String("arn:rg"), ReplicationGroupId: awssdk.String("rg")}}}},
		acm: &fakeACM{
			pages: [][]acmtypes.CertificateSummary{{{CertificateArn: awssdk.String("arn:cert")}}},
			certs: map[string]acmtypes.CertificateDetail{"arn:cert": {NotAfter: &exp}},
		},
		route53: &fakeR53{
			zones:   [][]r53types.HostedZone{{{Id: awssdk.String("/hostedzone/Z1")}}},
			records: map[string][][]r53types.ResourceRecordSet{"/hostedzone/Z1": {{rec("a.example.com.", r53types.RRTypeA, "")}}},
		},
		cloudwatch: &fakeCW{pages: [][]cwtypes.MetricAlarm{{alarm("x", "DBInstanceIdentifier", "good")}}},
		iam:        &fakeIAM{summary: map[string]int32{}},
	}
}

func staticFactory(c *clients) clientFactory {
	return func(context.Context, string) (*clients, error) { return c, nil }
}

type collected struct {
	facts []contracts.Fact
	audit *audit.Recorder
}

func run(t *testing.T, cfg config.Config, f clientFactory) (collected, error) {
	t.Helper()
	rec := &audit.Recorder{}
	s, err := newScout(cfg, scout.Env{Clock: contracts.FixedClock(testNow), Audit: rec}, f)
	if err != nil {
		t.Fatal(err)
	}
	var c collected
	c.audit = rec
	err = s.Collect(context.Background(), func(f contracts.Fact) { c.facts = append(c.facts, f) })
	return c, err
}

func awsConfig(regions ...string) config.Config {
	cfg := config.Default()
	cfg.Scouts.AWS = config.AWSScout{Enabled: true, Regions: regions}
	return cfg
}

func TestScoutEmitsEveryDocumentedFactKey(t *testing.T) {
	c, err := run(t, awsConfig("eu-west-1"), staticFactory(fullClients()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, f := range c.facts {
		if !slices.Contains(got[f.Resource.Kind], f.Key) {
			got[f.Resource.Kind] = append(got[f.Resource.Kind], f.Key)
		}
	}
	for kind, keys := range got {
		slices.Sort(keys)
		want := slices.Clone(FactKeys[kind])
		slices.Sort(want)
		if !slices.Equal(keys, want) {
			t.Errorf("kind %s: emitted keys %v, FactKeys says %v", kind, keys, want)
		}
	}
	for kind := range FactKeys {
		if _, ok := got[kind]; !ok {
			t.Errorf("kind %s is in FactKeys but was never emitted", kind)
		}
	}
	if s := (&Scout{}).Name(); s != "aws" {
		t.Errorf("Name = %q", s)
	}
}

func TestScoutRegionsAndGlobalServices(t *testing.T) {
	var regions []string
	f := func(_ context.Context, region string) (*clients, error) {
		regions = append(regions, region)
		return fullClients(), nil
	}
	c, err := run(t, awsConfig("eu-west-1", "us-east-1"), f)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(regions, []string{"eu-west-1", "us-east-1"}) {
		t.Errorf("clients built for %v", regions)
	}
	count := map[string]map[string]int{}
	for _, f := range c.facts {
		if count[f.Resource.Kind] == nil {
			count[f.Resource.Kind] = map[string]int{}
		}
		count[f.Resource.Kind][f.Resource.Region]++
	}
	if count["rds.db_instance"]["eu-west-1"] == 0 || count["rds.db_instance"]["us-east-1"] == 0 {
		t.Errorf("regional services run in every region: %v", count["rds.db_instance"])
	}
	for _, kind := range []string{"iam.account", "route53.record", "s3.account"} {
		if len(count[kind]) != 1 || count[kind][""] == 0 {
			t.Errorf("%s is global: collected once with no region, got %v", kind, count[kind])
		}
	}
}

func TestScoutEnvironmentFromAccountMapping(t *testing.T) {
	cfg := awsConfig("eu-west-1")
	cfg.Environments = map[string]config.Environment{"prod": {AWSAccounts: []string{"111111111111"}}}
	c, err := run(t, cfg, staticFactory(fullClients()))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range c.facts {
		if f.Resource.Environment != "prod" || f.Resource.Account != "111111111111" {
			t.Fatalf("fact %s/%s: env=%q account=%q", f.Resource.Kind, f.Key, f.Resource.Environment, f.Resource.Account)
		}
	}
}

func TestScoutSTSDeniedContinuesWithoutAccount(t *testing.T) {
	cl := fullClients()
	cl.sts = fakeSTS{err: accessDenied("AccessDenied")}
	c, err := run(t, awsConfig("eu-west-1"), staticFactory(cl))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.facts) == 0 {
		t.Fatal("collection should continue without an account id")
	}
	for _, f := range c.facts {
		if f.Resource.Kind == "s3.account" {
			t.Error("account-level facts need the account id")
		}
	}
	gaps := 0
	for _, k := range c.audit.Kinds() {
		if k == "scout.permission_gap" {
			gaps++
		}
	}
	if gaps != 1 {
		t.Errorf("want one permission gap for sts, got %d", gaps)
	}
}

func TestScoutErrorsAreJoinedAndOtherWorkContinues(t *testing.T) {
	boom, stsBoom, facBoom := errors.New("boom"), errors.New("sts down"), errors.New("no creds")
	cl := fullClients()
	cl.rds = &fakeRDS{errInstances: boom, errClusters: boom}
	calls := 0
	f := func(_ context.Context, region string) (*clients, error) {
		calls++
		if region == "ap-south-1" {
			return nil, facBoom
		}
		if region == "sa-east-1" {
			bad := fullClients()
			bad.sts = fakeSTS{err: stsBoom}
			return bad, nil
		}
		return cl, nil
	}
	c, err := run(t, awsConfig("ap-south-1", "sa-east-1", "eu-west-1"), f)
	for _, want := range []error{boom, stsBoom, facBoom} {
		if !errors.Is(err, want) {
			t.Errorf("joined error must contain %v, got %v", want, err)
		}
	}
	var kinds []string
	for _, f := range c.facts {
		if f.Resource.Region == "eu-west-1" {
			kinds = append(kinds, f.Resource.Kind)
		}
	}
	if !slices.Contains(kinds, "s3.bucket") || slices.Contains(kinds, "rds.db_instance") {
		t.Errorf("failing collectors must not stop the others: %v", kinds)
	}
	if calls != 3 {
		t.Errorf("every region must be attempted, got %d", calls)
	}
}

func TestScoutStopsWhenContextCancelled(t *testing.T) {
	s, err := newScout(awsConfig("eu-west-1"), scout.Env{Clock: contracts.FixedClock(testNow), Audit: audit.Discard{}}, staticFactory(fullClients()))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n := 0
	err = s.Collect(ctx, func(contracts.Fact) { n++ })
	if !errors.Is(err, context.Canceled) || n != 0 {
		t.Errorf("err=%v facts=%d", err, n)
	}
}

func TestNewRequiresRegions(t *testing.T) {
	cfg := config.Default()
	cfg.Scouts.AWS.Regions = nil
	if _, err := New(cfg, scout.Env{Clock: contracts.FixedClock(testNow), Audit: audit.Discard{}}); err == nil {
		t.Fatal("no regions configured must be an error")
	}
}

func TestRegisteredWithScoutRegistry(t *testing.T) {
	f, ok := scout.Lookup("aws")
	if !ok {
		t.Fatal("aws scout not registered")
	}
	s, err := f(awsConfig("eu-west-1"), scout.Env{Clock: contracts.FixedClock(testNow), Audit: audit.Discard{}})
	if err != nil || s.Name() != "aws" {
		t.Fatalf("factory: %v %v", s, err)
	}
	cfg := config.Default()
	cfg.Scouts.AWS.Regions = nil
	if _, err := f(cfg, scout.Env{}); err == nil {
		t.Error("registered factory must surface New's error")
	}
}

func TestSDKFactoryBuildsAllClients(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
	c, err := sdkFactory(config.AWSScout{Endpoint: "http://127.0.0.1:1"})(context.Background(), "eu-west-1")
	if err != nil {
		t.Fatal(err)
	}
	// The pointer-free check: an unreachable endpoint proves the override is used
	// (a real AWS endpoint would not fail this fast with a connection refusal).
	_, err = c.sts.GetCallerIdentity(context.Background(), &sts.GetCallerIdentityInput{})
	if err == nil {
		t.Fatal("expected connection failure against the overridden endpoint")
	}
	for name, v := range map[string]any{"rds": c.rds, "s3": c.s3, "s3control": c.s3control, "asg": c.asg, "ec2": c.ec2,
		"backup": c.backup, "elasticache": c.elasticache, "acm": c.acm, "route53": c.route53, "cloudwatch": c.cloudwatch, "iam": c.iam} {
		if v == nil {
			t.Errorf("client %s not built", name)
		}
	}
}

func TestSDKFactoryUnknownProfileFails(t *testing.T) {
	cfgFile := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(cfgFile, []byte("[default]\nregion=eu-west-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", cfgFile)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
	if _, err := sdkFactory(config.AWSScout{Profile: "does-not-exist"})(context.Background(), "eu-west-1"); err == nil {
		t.Fatal("unknown profile must fail")
	}
}

type cancellingSTS struct{ cancel context.CancelFunc }

func (c cancellingSTS) GetCallerIdentity(context.Context, *sts.GetCallerIdentityInput, ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	c.cancel()
	return &sts.GetCallerIdentityOutput{Account: awssdk.String("111111111111")}, nil
}

func TestScoutStopsBetweenCollectorsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cl := fullClients()
	cl.sts = cancellingSTS{cancel}
	s, err := newScout(awsConfig("eu-west-1"), scout.Env{Clock: contracts.FixedClock(testNow), Audit: audit.Discard{}}, staticFactory(cl))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	err = s.Collect(ctx, func(contracts.Fact) { n++ })
	if !errors.Is(err, context.Canceled) || n != 0 {
		t.Errorf("err=%v facts=%d", err, n)
	}
}

func TestScoutAlarmCountsNeedTheAlarmListing(t *testing.T) {
	counts := func(cl *clients) map[string]float64 {
		c, err := run(t, awsConfig("eu-west-1"), staticFactory(cl))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]float64{}
		for _, f := range c.facts {
			if f.Key == "alarms.count" && f.Resource.Kind != "cloudwatch.dimension" {
				n, _ := f.Int()
				out[f.Resource.Kind] = float64(n)
			}
		}
		return out
	}
	got := counts(fullClients())
	if got["rds.db_instance"] != 1 || len(got) != 4 {
		t.Errorf("listing succeeded: counts = %v, want one alarm on the instance and a count for each of the 4 kinds", got)
	}
	denied := fullClients()
	denied.cloudwatch = &fakeCW{err: accessDenied("AccessDenied")}
	if got := counts(denied); len(got) != 0 {
		t.Errorf("listing denied: counts = %v, want none", got)
	}
}
