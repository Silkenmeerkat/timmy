//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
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

	"github.com/Silkenmeerkat/timmy/internal/checks/engine"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/test/integration/harness"

	_ "github.com/Silkenmeerkat/timmy/internal/checks/aws" // registers the pack in-process
)

// findAWS scans the moto account (scout + engine, the way `timmy scan` will in
// M2) and returns the finding count per check id.
func findAWS(t *testing.T, endpoint string, disabled ...string) map[string]int {
	t.Helper()
	res := scanMoto(t, endpoint, nil)
	if res.err != nil {
		t.Fatalf("scan: %v", res.err)
	}
	ix := contracts.NewFactIndex(slices.Collect(maps.Values(res.facts))...)
	cfg := config.Default()
	cfg.Checks.Disabled = disabled
	found, errs := engine.Run(context.Background(), ix, cfg, check.All())
	if len(errs) != 0 {
		t.Fatalf("check errors: %v", errs)
	}
	counts := map[string]int{}
	for _, f := range found {
		counts[f.CheckID]++
		if len(f.Evidence) == 0 {
			t.Errorf("finding %s has no evidence", f.ID)
		}
	}
	return counts
}

// seedNeglected builds an account that breaks every rule the scout gives the
// checks the facts to see.
func seedNeglected(t *testing.T, ac awssdk.Config) {
	t.Helper()
	ctx := context.Background()
	r := rds.NewFromConfig(ac)
	_, err := r.CreateDBInstance(ctx, &rds.CreateDBInstanceInput{
		DBInstanceIdentifier: awssdk.String("orders"), DBInstanceClass: awssdk.String("db.t3.micro"), Engine: awssdk.String("mysql"),
		MasterUsername: awssdk.String("u"), MasterUserPassword: awssdk.String("password123"), AllocatedStorage: awssdk.Int32(20),
		BackupRetentionPeriod: awssdk.Int32(0),
		Tags:                  []rdstypes.Tag{{Key: awssdk.String("env"), Value: awssdk.String("prod")}},
	})
	must(t, "orders db", err)

	s := s3.NewFromConfig(ac, func(o *s3.Options) { o.UsePathStyle = true })
	_, err = s.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: awssdk.String("neglected-bucket")})
	must(t, "bucket", err)

	e := ec2.NewFromConfig(ac)
	vpc, err := e.CreateVpc(ctx, &ec2.CreateVpcInput{CidrBlock: awssdk.String("10.1.0.0/16")})
	must(t, "vpc", err)
	var first *ec2.CreateSubnetOutput
	for i, az := range []string{"us-east-1a", "us-east-1b"} {
		sub, err := e.CreateSubnet(ctx, &ec2.CreateSubnetInput{VpcId: vpc.Vpc.VpcId, CidrBlock: awssdk.String([]string{"10.1.1.0/24", "10.1.2.0/24"}[i]), AvailabilityZone: awssdk.String(az)})
		must(t, "subnet "+az, err)
		if first == nil {
			first = sub
		}
	}
	eip, err := e.AllocateAddress(ctx, &ec2.AllocateAddressInput{Domain: ec2types.DomainTypeVpc})
	must(t, "eip", err)
	_, err = e.CreateNatGateway(ctx, &ec2.CreateNatGatewayInput{SubnetId: first.Subnet.SubnetId, AllocationId: eip.AllocationId})
	must(t, "nat", err)
	_, err = e.CreateVolume(ctx, &ec2.CreateVolumeInput{AvailabilityZone: awssdk.String("us-east-1a"), Size: awssdk.Int32(1)})
	must(t, "volume", err)

	as := autoscaling.NewFromConfig(ac)
	_, err = as.CreateLaunchConfiguration(ctx, &autoscaling.CreateLaunchConfigurationInput{LaunchConfigurationName: awssdk.String("lc"), ImageId: awssdk.String("ami-12c6146b"), InstanceType: awssdk.String("t2.micro")})
	must(t, "launch config", err)
	_, err = as.CreateAutoScalingGroup(ctx, &autoscaling.CreateAutoScalingGroupInput{
		AutoScalingGroupName: awssdk.String("web"), LaunchConfigurationName: awssdk.String("lc"),
		MinSize: awssdk.Int32(1), MaxSize: awssdk.Int32(2), DesiredCapacity: awssdk.Int32(1),
		AvailabilityZones: []string{"us-east-1a"}, HealthCheckType: awssdk.String("EC2"),
		Tags: []astypes.Tag{{Key: awssdk.String("env"), Value: awssdk.String("prod")}},
	})
	must(t, "asg", err)

	_, err = elasticache.NewFromConfig(ac).CreateReplicationGroup(ctx, &elasticache.CreateReplicationGroupInput{
		ReplicationGroupId: awssdk.String("cache"), ReplicationGroupDescription: awssdk.String("cache"),
		Engine: awssdk.String("redis"), CacheNodeType: awssdk.String("cache.t3.micro"), NumCacheClusters: awssdk.Int32(1),
		AutomaticFailoverEnabled: awssdk.Bool(false),
	})
	must(t, "elasticache", err)

	r53 := route53.NewFromConfig(ac)
	z, err := r53.CreateHostedZone(ctx, &route53.CreateHostedZoneInput{Name: awssdk.String("example.com."), CallerReference: awssdk.String("ref")})
	must(t, "zone", err)
	for _, id := range []string{"blue", "green"} {
		_, err = r53.ChangeResourceRecordSets(ctx, &route53.ChangeResourceRecordSetsInput{HostedZoneId: z.HostedZone.Id, ChangeBatch: &r53types.ChangeBatch{Changes: []r53types.Change{{
			Action: r53types.ChangeActionCreate,
			ResourceRecordSet: &r53types.ResourceRecordSet{Name: awssdk.String("www.example.com."), Type: r53types.RRTypeA, TTL: awssdk.Int64(60),
				SetIdentifier: awssdk.String(id), Weight: awssdk.Int64(50),
				ResourceRecords: []r53types.ResourceRecord{{Value: awssdk.String("192.0.2.1")}}},
		}}}})
		must(t, "weighted record "+id, err)
	}

	// One alarm, on something else: CloudWatch is listed, but nothing watches our resources.
	_, err = cloudwatch.NewFromConfig(ac).PutMetricAlarm(ctx, &cloudwatch.PutMetricAlarmInput{
		AlarmName: awssdk.String("queue-depth"), Namespace: awssdk.String("AWS/SQS"), MetricName: awssdk.String("ApproximateNumberOfMessagesVisible"),
		ComparisonOperator: cwtypes.ComparisonOperatorGreaterThanThreshold, Threshold: awssdk.Float64(100), EvaluationPeriods: awssdk.Int32(1),
		Period: awssdk.Int32(60), Statistic: cwtypes.StatisticAverage,
		Dimensions: []cwtypes.Dimension{{Name: awssdk.String("QueueName"), Value: awssdk.String("jobs")}},
	})
	must(t, "alarm", err)
}

// wantNeglected is how many findings of each check the neglected account yields.
// Absent from it, by design of the scout and moto: aws.acm.expiring (moto issues
// no expiry date for an unvalidated certificate), aws.asg.ec2_health_only (the
// scout does not emit load_balancer.attached yet), aws.iam.root_keys (moto has no
// root keys to create) and aws.rds.* checks that need a cluster.
var wantNeglected = map[string]int{
	"aws.rds.backup_retention":       1,
	"aws.rds.pitr_disabled":          1,
	"aws.rds.single_az":              1,
	"aws.rds.no_deletion_protection": 1,
	"aws.rds.no_read_replica":        1,
	"aws.rds.restore_untested":       1,
	"aws.s3.versioning_off":          1,
	"aws.s3.public":                  1,
	"aws.s3.no_lifecycle":            1,
	"aws.asg.min_one":                1,
	"aws.asg.single_az":              1,
	"aws.elasticache.no_failover":    1,
	"aws.vpc.single_nat":             1,
	"aws.route53.no_health_check":    2,
	"aws.cloudwatch.no_alarm":        3,
	"aws.iam.root_no_mfa":            1,
}

func TestAWSChecksFindTheNeglectedAccount(t *testing.T) {
	harness.RequireDocker(t)
	endpoint := startMoto(t)
	seedNeglected(t, motoConfig(t, endpoint))
	got := findAWS(t, endpoint)
	for id, n := range wantNeglected {
		if got[id] != n {
			t.Errorf("%s: %d findings, want %d", id, got[id], n)
		}
	}
	// ebs.no_backup also sees the root volumes moto gives the ASG's instance.
	if got["aws.ebs.no_backup"] < 1 {
		t.Error("aws.ebs.no_backup: the unprotected volume was not flagged")
	}
	for id := range got {
		if _, ok := wantNeglected[id]; !ok && id != "aws.ebs.no_backup" {
			t.Errorf("unexpected findings from %s", id)
		}
	}
}

func TestBinaryChecksListIncludesTheAWSPack(t *testing.T) {
	r := harness.Run(t, t.TempDir(), nil, "checks", "list", "--format", "json")
	harness.WantCode(t, r, 0)
	var rows []map[string]string
	if err := json.Unmarshal([]byte(r.Stdout), &rows); err != nil {
		t.Fatalf("invalid json %q: %v", r.Stdout, err)
	}
	ids := map[string]bool{}
	for _, row := range rows {
		ids[row["id"]] = true
	}
	for id := range wantNeglected {
		if !ids[id] {
			t.Errorf("checks list lacks %s", id)
		}
	}
	for _, id := range []string{"aws.acm.expiring", "aws.asg.ec2_health_only", "aws.ebs.no_backup", "aws.iam.root_keys"} {
		if !ids[id] {
			t.Errorf("checks list lacks %s", id)
		}
	}
}

// seedWellKept builds an account every check should leave alone.
func seedWellKept(t *testing.T, ac awssdk.Config) {
	t.Helper()
	ctx := context.Background()
	r := rds.NewFromConfig(ac)
	_, err := r.CreateDBInstance(ctx, &rds.CreateDBInstanceInput{
		DBInstanceIdentifier: awssdk.String("orders"), DBInstanceClass: awssdk.String("db.t3.micro"), Engine: awssdk.String("postgres"),
		MasterUsername: awssdk.String("u"), MasterUserPassword: awssdk.String("password123"), AllocatedStorage: awssdk.Int32(20),
		MultiAZ: awssdk.Bool(true), BackupRetentionPeriod: awssdk.Int32(14), DeletionProtection: awssdk.Bool(true), StorageEncrypted: awssdk.Bool(true),
		Tags: []rdstypes.Tag{
			{Key: awssdk.String("env"), Value: awssdk.String("prod")},
			{Key: awssdk.String("timmy:last-restore-test"), Value: awssdk.String("2026-05-20")},
		},
	})
	must(t, "orders db", err)
	_, err = r.CreateDBInstanceReadReplica(ctx, &rds.CreateDBInstanceReadReplicaInput{
		DBInstanceIdentifier: awssdk.String("orders-replica"), SourceDBInstanceIdentifier: awssdk.String("orders"),
		DeletionProtection: awssdk.Bool(true), Tags: []rdstypes.Tag{{Key: awssdk.String("timmy:last-restore-test"), Value: awssdk.String("2026-05-20")}},
	})
	must(t, "replica", err)

	s := s3.NewFromConfig(ac, func(o *s3.Options) { o.UsePathStyle = true })
	_, err = s.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: awssdk.String("kept-bucket")})
	must(t, "bucket", err)
	_, err = s.PutBucketVersioning(ctx, &s3.PutBucketVersioningInput{Bucket: awssdk.String("kept-bucket"),
		VersioningConfiguration: &s3types.VersioningConfiguration{Status: s3types.BucketVersioningStatusEnabled}})
	must(t, "versioning", err)
	_, err = s.PutPublicAccessBlock(ctx, &s3.PutPublicAccessBlockInput{Bucket: awssdk.String("kept-bucket"),
		PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
			BlockPublicAcls: awssdk.Bool(true), BlockPublicPolicy: awssdk.Bool(true), IgnorePublicAcls: awssdk.Bool(true), RestrictPublicBuckets: awssdk.Bool(true)}})
	must(t, "public access block", err)
	_, err = s.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{Bucket: awssdk.String("kept-bucket"),
		LifecycleConfiguration: &s3types.BucketLifecycleConfiguration{Rules: []s3types.LifecycleRule{{
			ID: awssdk.String("expire"), Status: s3types.ExpirationStatusEnabled, Filter: &s3types.LifecycleRuleFilter{Prefix: awssdk.String("tmp/")},
			Expiration: &s3types.LifecycleExpiration{Days: awssdk.Int32(30)}}}}})
	must(t, "lifecycle", err)

	e := ec2.NewFromConfig(ac)
	vpc, err := e.CreateVpc(ctx, &ec2.CreateVpcInput{CidrBlock: awssdk.String("10.1.0.0/16")})
	must(t, "vpc", err)
	for i, az := range []string{"us-east-1a", "us-east-1b"} {
		sub, err := e.CreateSubnet(ctx, &ec2.CreateSubnetInput{VpcId: vpc.Vpc.VpcId, CidrBlock: awssdk.String([]string{"10.1.1.0/24", "10.1.2.0/24"}[i]), AvailabilityZone: awssdk.String(az)})
		must(t, "subnet "+az, err)
		eip, err := e.AllocateAddress(ctx, &ec2.AllocateAddressInput{Domain: ec2types.DomainTypeVpc})
		must(t, "eip", err)
		_, err = e.CreateNatGateway(ctx, &ec2.CreateNatGatewayInput{SubnetId: sub.Subnet.SubnetId, AllocationId: eip.AllocationId})
		must(t, "nat "+az, err)
	}
	_, err = e.CreateVolume(ctx, &ec2.CreateVolumeInput{AvailabilityZone: awssdk.String("us-east-1a"), Size: awssdk.Int32(1)})
	must(t, "volume", err)

	as := autoscaling.NewFromConfig(ac)
	_, err = as.CreateLaunchConfiguration(ctx, &autoscaling.CreateLaunchConfigurationInput{LaunchConfigurationName: awssdk.String("lc"), ImageId: awssdk.String("ami-12c6146b"), InstanceType: awssdk.String("t2.micro")})
	must(t, "launch config", err)
	_, err = as.CreateAutoScalingGroup(ctx, &autoscaling.CreateAutoScalingGroupInput{
		AutoScalingGroupName: awssdk.String("web"), LaunchConfigurationName: awssdk.String("lc"),
		MinSize: awssdk.Int32(2), MaxSize: awssdk.Int32(4), DesiredCapacity: awssdk.Int32(2),
		AvailabilityZones: []string{"us-east-1a", "us-east-1b"}, HealthCheckType: awssdk.String("ELB"),
	})
	must(t, "asg", err)

	_, err = elasticache.NewFromConfig(ac).CreateReplicationGroup(ctx, &elasticache.CreateReplicationGroupInput{
		ReplicationGroupId: awssdk.String("cache"), ReplicationGroupDescription: awssdk.String("cache"),
		Engine: awssdk.String("redis"), CacheNodeType: awssdk.String("cache.t3.micro"), NumCacheClusters: awssdk.Int32(2),
		AutomaticFailoverEnabled: awssdk.Bool(true),
	})
	must(t, "elasticache", err)

	r53 := route53.NewFromConfig(ac)
	z, err := r53.CreateHostedZone(ctx, &route53.CreateHostedZoneInput{Name: awssdk.String("example.com."), CallerReference: awssdk.String("ref")})
	must(t, "zone", err)
	hc, err := r53.CreateHealthCheck(ctx, &route53.CreateHealthCheckInput{CallerReference: awssdk.String("hc"), HealthCheckConfig: &r53types.HealthCheckConfig{
		Type: r53types.HealthCheckTypeHttp, IPAddress: awssdk.String("192.0.2.1"), Port: awssdk.Int32(80), ResourcePath: awssdk.String("/")}})
	must(t, "health check", err)
	_, err = r53.ChangeResourceRecordSets(ctx, &route53.ChangeResourceRecordSetsInput{HostedZoneId: z.HostedZone.Id, ChangeBatch: &r53types.ChangeBatch{Changes: []r53types.Change{{
		Action: r53types.ChangeActionCreate,
		ResourceRecordSet: &r53types.ResourceRecordSet{Name: awssdk.String("www.example.com."), Type: r53types.RRTypeA, TTL: awssdk.Int64(60),
			SetIdentifier: awssdk.String("blue"), Weight: awssdk.Int64(100), HealthCheckId: hc.HealthCheck.Id,
			ResourceRecords: []r53types.ResourceRecord{{Value: awssdk.String("192.0.2.1")}}},
	}}}})
	must(t, "weighted record", err)

	// Snapshot every volume, including the root volumes moto gives the group's instances.
	vols, err := e.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{})
	must(t, "volumes", err)
	for _, v := range vols.Volumes {
		_, err = e.CreateSnapshot(ctx, &ec2.CreateSnapshotInput{VolumeId: v.VolumeId})
		must(t, "snapshot "+awssdk.ToString(v.VolumeId), err)
	}

	cw := cloudwatch.NewFromConfig(ac)
	for _, d := range [][2]string{{"DBInstanceIdentifier", "orders"}, {"DBInstanceIdentifier", "orders-replica"}, {"AutoScalingGroupName", "web"}, {"ReplicationGroupId", "cache"}} {
		_, err = cw.PutMetricAlarm(ctx, &cloudwatch.PutMetricAlarmInput{
			AlarmName: awssdk.String("alarm-" + d[1]), Namespace: awssdk.String("AWS/Test"), MetricName: awssdk.String("CPUUtilization"),
			ComparisonOperator: cwtypes.ComparisonOperatorGreaterThanThreshold, Threshold: awssdk.Float64(80), EvaluationPeriods: awssdk.Int32(1),
			Period: awssdk.Int32(60), Statistic: cwtypes.StatisticAverage,
			Dimensions: []cwtypes.Dimension{{Name: awssdk.String(d[0]), Value: awssdk.String(d[1])}},
		})
		must(t, "alarm "+d[1], err)
	}
}

func TestAWSChecksLeaveAWellKeptAccountAlone(t *testing.T) {
	harness.RequireDocker(t)
	endpoint := startMoto(t)
	seedWellKept(t, motoConfig(t, endpoint))
	// moto never has root MFA, so that one finding is expected and switched off.
	got := findAWS(t, endpoint, "aws.iam.root_no_mfa")
	if len(got) != 0 {
		t.Errorf("findings on a well kept account: %v", got)
	}
}
