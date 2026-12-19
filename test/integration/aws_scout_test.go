//go:build integration

package integration

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	astypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/s3control"
	cptypes "github.com/aws/aws-sdk-go-v2/service/s3control/types"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/scouts/aws"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

const (
	motoAccount = "123456789012"
	motoRegion  = "us-east-1"
)

var motoNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// startMoto runs a moto server container and returns its endpoint URL.
func startMoto(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "motoserver/moto:latest",
			ExposedPorts: []string{"5000/tcp"},
			WaitingFor:   wait.ForHTTP("/moto-api/").WithPort("5000/tcp").WithStartupTimeout(2 * time.Minute),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("starting moto: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(c) })
	host, err := c.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	port, err := c.MappedPort(ctx, "5000/tcp")
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("http://%s:%s", host, port.Port())
}

func motoConfig(t *testing.T, endpoint string) awssdk.Config {
	t.Helper()
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", t.TempDir()+"/none")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", t.TempDir()+"/none")
	ac, err := awsconfig.LoadDefaultConfig(context.Background(), awsconfig.WithRegion(motoRegion))
	if err != nil {
		t.Fatal(err)
	}
	ac.BaseEndpoint = awssdk.String(endpoint)
	return ac
}

func must(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("seeding %s: %v", what, err)
	}
}

// seedMoto builds a small account: a well-protected stack and a neglected one.
// Seeding uses mutating SDK calls, which is fine here: this is test code
// against a throwaway emulator, never the scout.
func seedMoto(t *testing.T, ac awssdk.Config) {
	t.Helper()
	ctx := context.Background()

	r := rds.NewFromConfig(ac)
	_, err := r.CreateDBInstance(ctx, &rds.CreateDBInstanceInput{
		DBInstanceIdentifier: awssdk.String("good-db"), DBInstanceClass: awssdk.String("db.t3.micro"), Engine: awssdk.String("postgres"),
		MasterUsername: awssdk.String("u"), MasterUserPassword: awssdk.String("password123"), AllocatedStorage: awssdk.Int32(20),
		MultiAZ: awssdk.Bool(true), BackupRetentionPeriod: awssdk.Int32(7), DeletionProtection: awssdk.Bool(true), StorageEncrypted: awssdk.Bool(true),
		Tags: []rdstypes.Tag{{Key: awssdk.String("env"), Value: awssdk.String("staging")}},
	})
	must(t, "good-db", err)
	_, err = r.CreateDBInstance(ctx, &rds.CreateDBInstanceInput{
		DBInstanceIdentifier: awssdk.String("bad-db"), DBInstanceClass: awssdk.String("db.t3.micro"), Engine: awssdk.String("mysql"),
		MasterUsername: awssdk.String("u"), MasterUserPassword: awssdk.String("password123"), AllocatedStorage: awssdk.Int32(20),
		BackupRetentionPeriod: awssdk.Int32(0),
	})
	must(t, "bad-db", err)
	_, err = r.CreateDBSnapshot(ctx, &rds.CreateDBSnapshotInput{DBInstanceIdentifier: awssdk.String("good-db"), DBSnapshotIdentifier: awssdk.String("good-snap")})
	must(t, "snapshot", err)
	_, err = r.CreateDBCluster(ctx, &rds.CreateDBClusterInput{
		DBClusterIdentifier: awssdk.String("aurora"), Engine: awssdk.String("aurora-postgresql"),
		MasterUsername: awssdk.String("u"), MasterUserPassword: awssdk.String("password123"),
	})
	must(t, "cluster", err)

	s := s3.NewFromConfig(ac, func(o *s3.Options) { o.UsePathStyle = true })
	for _, b := range []string{"good-bucket", "bad-bucket"} {
		_, err = s.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: awssdk.String(b)})
		must(t, b, err)
	}
	_, err = s.PutBucketVersioning(ctx, &s3.PutBucketVersioningInput{Bucket: awssdk.String("good-bucket"),
		VersioningConfiguration: &s3types.VersioningConfiguration{Status: s3types.BucketVersioningStatusEnabled}})
	must(t, "versioning", err)
	_, err = s.PutPublicAccessBlock(ctx, &s3.PutPublicAccessBlockInput{Bucket: awssdk.String("good-bucket"),
		PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
			BlockPublicAcls: awssdk.Bool(true), BlockPublicPolicy: awssdk.Bool(true), IgnorePublicAcls: awssdk.Bool(true), RestrictPublicBuckets: awssdk.Bool(true)}})
	must(t, "pab", err)
	_, err = s.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{Bucket: awssdk.String("good-bucket"),
		LifecycleConfiguration: &s3types.BucketLifecycleConfiguration{Rules: []s3types.LifecycleRule{{
			ID: awssdk.String("expire"), Status: s3types.ExpirationStatusEnabled, Filter: &s3types.LifecycleRuleFilter{Prefix: awssdk.String("tmp/")},
			Expiration: &s3types.LifecycleExpiration{Days: awssdk.Int32(30)}}}}})
	must(t, "lifecycle", err)
	_, err = s.PutBucketEncryption(ctx, &s3.PutBucketEncryptionInput{Bucket: awssdk.String("good-bucket"),
		ServerSideEncryptionConfiguration: &s3types.ServerSideEncryptionConfiguration{Rules: []s3types.ServerSideEncryptionRule{{
			ApplyServerSideEncryptionByDefault: &s3types.ServerSideEncryptionByDefault{SSEAlgorithm: s3types.ServerSideEncryptionAes256}}}}})
	must(t, "encryption", err)
	cp := s3control.NewFromConfig(ac)
	_, err = cp.PutPublicAccessBlock(ctx, &s3control.PutPublicAccessBlockInput{AccountId: awssdk.String(motoAccount),
		PublicAccessBlockConfiguration: &cptypes.PublicAccessBlockConfiguration{BlockPublicAcls: awssdk.Bool(true), BlockPublicPolicy: awssdk.Bool(true)}})
	must(t, "account pab", err)

	e := ec2.NewFromConfig(ac)
	vpc, err := e.CreateVpc(ctx, &ec2.CreateVpcInput{CidrBlock: awssdk.String("10.0.0.0/16")})
	must(t, "vpc", err)
	sub, err := e.CreateSubnet(ctx, &ec2.CreateSubnetInput{VpcId: vpc.Vpc.VpcId, CidrBlock: awssdk.String("10.0.1.0/24"), AvailabilityZone: awssdk.String("us-east-1a")})
	must(t, "subnet", err)
	eip, err := e.AllocateAddress(ctx, &ec2.AllocateAddressInput{Domain: ec2types.DomainTypeVpc})
	must(t, "eip", err)
	_, err = e.CreateNatGateway(ctx, &ec2.CreateNatGatewayInput{SubnetId: sub.Subnet.SubnetId, AllocationId: eip.AllocationId})
	must(t, "nat", err)
	vol, err := e.CreateVolume(ctx, &ec2.CreateVolumeInput{AvailabilityZone: awssdk.String("us-east-1a"), Size: awssdk.Int32(1)})
	must(t, "volume", err)
	_, err = e.CreateSnapshot(ctx, &ec2.CreateSnapshotInput{VolumeId: vol.VolumeId})
	must(t, "ebs snapshot", err)
	_, err = e.RunInstances(ctx, &ec2.RunInstancesInput{ImageId: awssdk.String("ami-12c6146b"), MinCount: awssdk.Int32(1), MaxCount: awssdk.Int32(1), SubnetId: sub.Subnet.SubnetId})
	must(t, "instance", err)

	as := autoscaling.NewFromConfig(ac)
	_, err = as.CreateLaunchConfiguration(ctx, &autoscaling.CreateLaunchConfigurationInput{LaunchConfigurationName: awssdk.String("lc"), ImageId: awssdk.String("ami-12c6146b"), InstanceType: awssdk.String("t2.micro")})
	must(t, "launch config", err)
	_, err = as.CreateAutoScalingGroup(ctx, &autoscaling.CreateAutoScalingGroupInput{
		AutoScalingGroupName: awssdk.String("web"), LaunchConfigurationName: awssdk.String("lc"),
		MinSize: awssdk.Int32(2), MaxSize: awssdk.Int32(6), DesiredCapacity: awssdk.Int32(3),
		AvailabilityZones: []string{"us-east-1a", "us-east-1b"}, HealthCheckType: awssdk.String("EC2"),
		Tags: []astypes.Tag{{Key: awssdk.String("env"), Value: awssdk.String("prod"), PropagateAtLaunch: awssdk.Bool(false)}},
	})
	must(t, "asg", err)

	ec := elasticache.NewFromConfig(ac)
	_, err = ec.CreateReplicationGroup(ctx, &elasticache.CreateReplicationGroupInput{
		ReplicationGroupId: awssdk.String("cache"), ReplicationGroupDescription: awssdk.String("cache"),
		Engine: awssdk.String("redis"), CacheNodeType: awssdk.String("cache.t3.micro"), NumCacheClusters: awssdk.Int32(2),
		AutomaticFailoverEnabled: awssdk.Bool(true),
	})
	must(t, "elasticache", err)

	_, err = acm.NewFromConfig(ac).RequestCertificate(ctx, &acm.RequestCertificateInput{DomainName: awssdk.String("example.com")})
	must(t, "acm", err)

	r53 := route53.NewFromConfig(ac)
	z, err := r53.CreateHostedZone(ctx, &route53.CreateHostedZoneInput{Name: awssdk.String("example.com."), CallerReference: awssdk.String("ref")})
	must(t, "zone", err)
	_, err = r53.ChangeResourceRecordSets(ctx, &route53.ChangeResourceRecordSetsInput{HostedZoneId: z.HostedZone.Id, ChangeBatch: &r53types.ChangeBatch{Changes: []r53types.Change{{
		Action: r53types.ChangeActionCreate,
		ResourceRecordSet: &r53types.ResourceRecordSet{Name: awssdk.String("www.example.com."), Type: r53types.RRTypeA, TTL: awssdk.Int64(60),
			ResourceRecords: []r53types.ResourceRecord{{Value: awssdk.String("192.0.2.1")}}},
	}}}})
	must(t, "record", err)
	_, err = r53.ChangeResourceRecordSets(ctx, &route53.ChangeResourceRecordSetsInput{HostedZoneId: z.HostedZone.Id, ChangeBatch: &r53types.ChangeBatch{Changes: []r53types.Change{{
		Action: r53types.ChangeActionCreate,
		ResourceRecordSet: &r53types.ResourceRecordSet{Name: awssdk.String("api.example.com."), Type: r53types.RRTypeA, TTL: awssdk.Int64(60),
			SetIdentifier: awssdk.String("blue"), Weight: awssdk.Int64(10),
			ResourceRecords: []r53types.ResourceRecord{{Value: awssdk.String("192.0.2.2")}}},
	}}}})
	must(t, "weighted record", err)

	_, err = cloudwatch.NewFromConfig(ac).PutMetricAlarm(ctx, &cloudwatch.PutMetricAlarmInput{
		AlarmName: awssdk.String("db-cpu"), Namespace: awssdk.String("AWS/RDS"), MetricName: awssdk.String("CPUUtilization"),
		ComparisonOperator: cwtypes.ComparisonOperatorGreaterThanThreshold, Threshold: awssdk.Float64(80), EvaluationPeriods: awssdk.Int32(1),
		Period: awssdk.Int32(60), Statistic: cwtypes.StatisticAverage,
		Dimensions: []cwtypes.Dimension{{Name: awssdk.String("DBInstanceIdentifier"), Value: awssdk.String("good-db")}},
	})
	must(t, "alarm", err)
}

type scanResult struct {
	facts map[string]contracts.Fact // "kind|id|key"
	audit *audit.Recorder
	err   error
}

func scanMoto(t *testing.T, endpoint string, env map[string]config.Environment) scanResult {
	t.Helper()
	cfg := config.Default()
	cfg.Environments = env
	cfg.Scouts.AWS = config.AWSScout{Enabled: true, Regions: []string{motoRegion}, Endpoint: endpoint}
	rec := &audit.Recorder{}
	f, ok := scout.Lookup("aws")
	if !ok {
		t.Fatal("aws scout is not registered (blank import missing)")
	}
	s, err := f(cfg, scout.Env{Clock: contracts.FixedClock(motoNow), Audit: rec})
	if err != nil {
		t.Fatal(err)
	}
	res := scanResult{facts: map[string]contracts.Fact{}, audit: rec}
	res.err = s.Collect(context.Background(), func(f contracts.Fact) { res.facts[f.Resource.Kind+"|"+f.Resource.ID+"|"+f.Key] = f })
	return res
}

// value finds the single fact of kind/key whose resource id ends with idSuffix
// (moto generates random ids, so tests address resources by their stable tail).
func (r scanResult) value(t *testing.T, kind, idSuffix, key string) any {
	t.Helper()
	var found []contracts.Fact
	for _, f := range r.facts {
		if f.Resource.Kind == kind && f.Key == key && strings.HasSuffix(f.Resource.ID, idSuffix) {
			found = append(found, f)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly one %s fact %s on *%s, got %d", kind, key, idSuffix, len(found))
	}
	return found[0].Value
}

func (r scanResult) expect(t *testing.T, kind, idSuffix string, want map[string]any) {
	t.Helper()
	for key, w := range want {
		if got := r.value(t, kind, idSuffix, key); !reflect.DeepEqual(got, w) {
			t.Errorf("%s *%s %s = %#v, want %#v", kind, idSuffix, key, got, w)
		}
	}
}

func TestAWSScoutAgainstMoto(t *testing.T) {
	harness.RequireDocker(t)
	endpoint := startMoto(t)
	ac := motoConfig(t, endpoint)
	seedMoto(t, ac)

	res := scanMoto(t, endpoint, nil)
	if res.err != nil {
		t.Fatalf("scan: %v", res.err)
	}
	for _, k := range res.audit.Kinds() {
		t.Errorf("unexpected audit event %s (a full-access scan must have no permission gaps)", k)
	}

	// Every kind the scout documents is present, with exactly its documented keys.
	keys := map[string][]string{}
	for _, f := range res.facts {
		if !slices.Contains(keys[f.Resource.Kind], f.Key) {
			keys[f.Resource.Kind] = append(keys[f.Resource.Kind], f.Key)
		}
	}
	for kind, want := range aws.FactKeys {
		got := slices.Clone(keys[kind])
		slices.Sort(got)
		w := slices.Clone(want)
		slices.Sort(w)
		if !slices.Equal(got, w) {
			t.Errorf("kind %s: keys %v, want %v", kind, got, w)
		}
	}

	res.expect(t, "rds.db_instance", ":db:good-db", map[string]any{
		"multi_az": true, "backup.retention_days": float64(7), "backup.pitr_enabled": true, "deletion_protection": true,
		"read_replicas.count": float64(0), "storage_encrypted": true, "engine": "postgres", "alarms.count": float64(1),
	})
	res.expect(t, "rds.db_instance", ":db:bad-db", map[string]any{
		"multi_az": false, "backup.retention_days": float64(0), "backup.pitr_enabled": false, "deletion_protection": false,
		"storage_encrypted": false, "engine": "mysql", "alarms.count": float64(0),
	})
	res.expect(t, "rds.db_cluster", ":cluster:aurora", map[string]any{"engine": "aurora-postgresql", "deletion_protection": false})
	if ts, _ := res.value(t, "rds.db_instance", ":db:good-db", "snapshot.latest_at").(string); ts == "" {
		t.Error("good-db has a snapshot: snapshot.latest_at must be a timestamp")
	} else if _, err := time.Parse(time.RFC3339, ts); err != nil {
		t.Errorf("snapshot.latest_at not RFC3339: %v", err)
	}

	res.expect(t, "s3.bucket", ":good-bucket", map[string]any{
		"versioning.status": "Enabled", "public_access_block.block_public_acls": true, "public_access_block.block_public_policy": true,
		"public_access_block.ignore_public_acls": true, "public_access_block.restrict_public_buckets": true,
		"lifecycle.rules_count": float64(1), "encryption.enabled": true, "object_lock.enabled": false,
	})
	res.expect(t, "s3.bucket", ":bad-bucket", map[string]any{
		"versioning.status": "Disabled", "public_access_block.block_public_acls": false, "public_access_block.block_public_policy": false,
		"public_access_block.ignore_public_acls": false, "public_access_block.restrict_public_buckets": false,
		"lifecycle.rules_count": float64(0), "encryption.enabled": false, "object_lock.enabled": false,
	})
	res.expect(t, "s3.account", motoAccount, map[string]any{
		"public_access_block.block_public_acls": true, "public_access_block.block_public_policy": true,
		"public_access_block.ignore_public_acls": false, "public_access_block.restrict_public_buckets": false,
	})

	res.expect(t, "ec2.autoscaling_group", "autoScalingGroupName/web", map[string]any{
		"min_size": float64(2), "max_size": float64(6), "desired": float64(3), "health_check_type": "EC2",
		"azs": []any{"us-east-1a", "us-east-1b"}, "load_balancer.attached": false, "alarms.count": float64(0),
	})
	res.expect(t, "elasticache.replication_group", ":replicationgroup:cache", map[string]any{"automatic_failover": true, "alarms.count": float64(0)})
	res.expect(t, "route53.record", "/recordset/www.example.com./A", map[string]any{"type": "A", "health_check.attached": false, "routing_policy": "simple"})
	res.expect(t, "route53.record", "/recordset/api.example.com./A/blue", map[string]any{"routing_policy": "weighted"})
	res.expect(t, "cloudwatch.dimension", "DBInstanceIdentifier/good-db", map[string]any{"alarms.count": float64(1), "alarms.names": []any{"db-cpu"}})
	res.expect(t, "iam.account", ":root", map[string]any{"root.access_keys_present": false, "root.mfa_enabled": false})

	// The seeded NAT gateway sits in us-east-1a of exactly one VPC.
	natVPCs := 0
	for _, f := range res.facts {
		if f.Resource.Kind == "network.vpc" && f.Key == "nat_gateway.count" && f.Value == float64(1) {
			natVPCs++
			if got := res.value(t, "network.vpc", f.Resource.ID, "nat_gateway.azs"); !reflect.DeepEqual(got, []any{"us-east-1a"}) {
				t.Errorf("nat_gateway.azs = %v", got)
			}
		}
		if f.Resource.Kind == "ec2.nat_gateway" && f.Key == "state" && f.Value != "available" {
			t.Errorf("nat state %v", f.Value)
		}
	}
	if natVPCs != 1 {
		t.Errorf("want one VPC with one NAT gateway, got %d", natVPCs)
	}
	for _, f := range res.facts {
		if f.Resource.Account != motoAccount || (f.Resource.Region != motoRegion && f.Resource.Region != "") {
			t.Fatalf("bad account/region on %+v", f.Resource)
		}
	}
}

func TestAWSScoutEnvironments(t *testing.T) {
	harness.RequireDocker(t)
	endpoint := startMoto(t)
	seedMoto(t, motoConfig(t, endpoint))

	envOf := func(res scanResult, kind, suffix string) string {
		for _, f := range res.facts {
			if f.Resource.Kind == kind && strings.HasSuffix(f.Resource.ID, suffix) {
				return f.Resource.Environment
			}
		}
		t.Fatalf("no %s *%s", kind, suffix)
		return ""
	}
	// Unmapped account: the env tag decides.
	res := scanMoto(t, endpoint, nil)
	if res.err != nil {
		t.Fatal(res.err)
	}
	if got := envOf(res, "rds.db_instance", ":db:good-db"); got != "staging" {
		t.Errorf("tagged db environment = %q", got)
	}
	if got := envOf(res, "ec2.autoscaling_group", "autoScalingGroupName/web"); got != "prod" {
		t.Errorf("tagged asg environment = %q", got)
	}
	if got := envOf(res, "rds.db_instance", ":db:bad-db"); got != "" {
		t.Errorf("untagged db has environment %q", got)
	}

	// Mapped account: the configured environment wins over the tag.
	res = scanMoto(t, endpoint, map[string]config.Environment{"qa": {AWSAccounts: []string{motoAccount}}})
	if res.err != nil {
		t.Fatal(res.err)
	}
	if got := envOf(res, "rds.db_instance", ":db:good-db"); got != "qa" {
		t.Errorf("mapped account environment = %q", got)
	}
}
