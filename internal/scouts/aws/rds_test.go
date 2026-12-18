package aws

import (
	"context"
	"errors"
	"testing"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/rds/types"

	"github.com/Silkenmeerkat/timmy/internal/config"
)

type fakeRDS struct {
	instances                     [][]types.DBInstance
	clusterPages                  [][]types.DBCluster
	snapshots                     [][]types.DBSnapshot
	clusterSnapshots              [][]types.DBClusterSnapshot
	errInstances, errClusters     error
	errSnapshots, errClusterSnaps error
}

func (f *fakeRDS) DescribeDBInstances(_ context.Context, in *rds.DescribeDBInstancesInput, _ ...func(*rds.Options)) (*rds.DescribeDBInstancesOutput, error) {
	i := page(in.Marker)
	return &rds.DescribeDBInstancesOutput{DBInstances: at(f.instances, i), Marker: next(i, len(f.instances))}, f.errInstances
}

func (f *fakeRDS) DescribeDBClusters(_ context.Context, in *rds.DescribeDBClustersInput, _ ...func(*rds.Options)) (*rds.DescribeDBClustersOutput, error) {
	i := page(in.Marker)
	return &rds.DescribeDBClustersOutput{DBClusters: at(f.clusterPages, i), Marker: next(i, len(f.clusterPages))}, f.errClusters
}

func (f *fakeRDS) DescribeDBSnapshots(_ context.Context, in *rds.DescribeDBSnapshotsInput, _ ...func(*rds.Options)) (*rds.DescribeDBSnapshotsOutput, error) {
	i := page(in.Marker)
	return &rds.DescribeDBSnapshotsOutput{DBSnapshots: at(f.snapshots, i), Marker: next(i, len(f.snapshots))}, f.errSnapshots
}

func (f *fakeRDS) DescribeDBClusterSnapshots(_ context.Context, in *rds.DescribeDBClusterSnapshotsInput, _ ...func(*rds.Options)) (*rds.DescribeDBClusterSnapshotsOutput, error) {
	i := page(in.Marker)
	return &rds.DescribeDBClusterSnapshotsOutput{DBClusterSnapshots: at(f.clusterSnapshots, i), Marker: next(i, len(f.clusterSnapshots))}, f.errClusterSnaps
}

const (
	rdsGood    = "arn:aws:rds:eu-west-1:111111111111:db:good"
	rdsBad     = "arn:aws:rds:eu-west-1:111111111111:db:bad"
	rdsCluster = "arn:aws:rds:eu-west-1:111111111111:cluster:aurora"
)

var (
	tRestorable = time.Date(2026, 5, 31, 23, 55, 0, 0, time.UTC)
	tSnapOld    = time.Date(2026, 5, 1, 3, 0, 0, 0, time.UTC)
	tSnapNew    = time.Date(2026, 5, 30, 3, 0, 0, 0, time.UTC)
)

func goodInstance() types.DBInstance {
	return types.DBInstance{
		DBInstanceIdentifier: awssdk.String("good"), DBInstanceArn: awssdk.String(rdsGood),
		MultiAZ: awssdk.Bool(true), BackupRetentionPeriod: awssdk.Int32(7),
		DeletionProtection: awssdk.Bool(true), StorageEncrypted: awssdk.Bool(true),
		Engine: awssdk.String("postgres"), LatestRestorableTime: &tRestorable,
		ReadReplicaDBInstanceIdentifiers: []string{"r1", "r2"},
		TagList:                          []types.Tag{{Key: awssdk.String("env"), Value: awssdk.String("staging")}},
	}
}

func badInstance() types.DBInstance {
	return types.DBInstance{
		DBInstanceIdentifier: awssdk.String("bad"), DBInstanceArn: awssdk.String(rdsBad),
		MultiAZ: awssdk.Bool(false), BackupRetentionPeriod: awssdk.Int32(0),
		DeletionProtection: awssdk.Bool(false), StorageEncrypted: awssdk.Bool(false),
		Engine: awssdk.String("mysql"),
	}
}

func TestRDSInstancesGoodAndBadAcrossPages(t *testing.T) {
	api := &fakeRDS{
		instances: [][]types.DBInstance{{goodInstance()}, {badInstance()}},
		snapshots: [][]types.DBSnapshot{
			{{DBInstanceIdentifier: awssdk.String("good"), SnapshotCreateTime: &tSnapOld}},
			{{DBInstanceIdentifier: awssdk.String("good"), SnapshotCreateTime: &tSnapNew},
				{DBInstanceIdentifier: awssdk.String("other"), SnapshotCreateTime: &tSnapNew},
				{DBInstanceIdentifier: awssdk.String("good")}}, // snapshot still creating: no time
		},
	}
	h := newHarness(config.Default())
	if err := collectRDS(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	const k = "rds.db_instance|"
	h.assertFacts(t, map[string]any{
		k + rdsGood + "|multi_az":               true,
		k + rdsGood + "|backup.retention_days":  float64(7),
		k + rdsGood + "|backup.pitr_enabled":    true,
		k + rdsGood + "|deletion_protection":    true,
		k + rdsGood + "|read_replicas.count":    float64(2),
		k + rdsGood + "|storage_encrypted":      true,
		k + rdsGood + "|engine":                 "postgres",
		k + rdsGood + "|latest_restorable_time": "2026-05-31T23:55:00Z",
		k + rdsGood + "|snapshot.latest_at":     "2026-05-30T03:00:00Z",
		k + rdsBad + "|multi_az":                false,
		k + rdsBad + "|backup.retention_days":   float64(0),
		k + rdsBad + "|backup.pitr_enabled":     false,
		k + rdsBad + "|deletion_protection":     false,
		k + rdsBad + "|read_replicas.count":     float64(0),
		k + rdsBad + "|storage_encrypted":       false,
		k + rdsBad + "|engine":                  "mysql",
		k + rdsBad + "|latest_restorable_time":  nil,
		k + rdsBad + "|snapshot.latest_at":      nil,
	})
	if got := h.facts[0].Resource.Environment; got != "staging" {
		t.Errorf("env tag should set environment, got %q", got)
	}
	if got := h.facts[0].Source; got != "aws:rds:DescribeDBInstances" {
		t.Errorf("source %q", got)
	}
}

func TestRDSPitrNeedsRetentionAndRestorableTime(t *testing.T) {
	retentionOnly := badInstance()
	retentionOnly.BackupRetentionPeriod = awssdk.Int32(5) // retention but never restorable
	timeOnly := goodInstance()
	timeOnly.DBInstanceArn = awssdk.String("arn:time-only")
	timeOnly.BackupRetentionPeriod = awssdk.Int32(0)
	api := &fakeRDS{instances: [][]types.DBInstance{{retentionOnly, timeOnly}}}
	h := newHarness(config.Default())
	if err := collectRDS(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	v := h.values()
	if v["rds.db_instance|"+rdsBad+"|backup.pitr_enabled"] != false || v["rds.db_instance|arn:time-only|backup.pitr_enabled"] != false {
		t.Errorf("pitr requires both retention>0 and a restorable time: %v", v)
	}
}

func TestRDSClusters(t *testing.T) {
	cl := types.DBCluster{
		DBClusterIdentifier: awssdk.String("aurora"), DBClusterArn: awssdk.String(rdsCluster),
		MultiAZ: awssdk.Bool(true), BackupRetentionPeriod: awssdk.Int32(14),
		DeletionProtection: awssdk.Bool(true), StorageEncrypted: awssdk.Bool(true),
		Engine: awssdk.String("aurora-postgresql"), LatestRestorableTime: &tRestorable,
		DBClusterMembers: []types.DBClusterMember{
			{IsClusterWriter: awssdk.Bool(true)}, {IsClusterWriter: awssdk.Bool(false)}, {IsClusterWriter: awssdk.Bool(false)},
		},
	}
	api := &fakeRDS{
		clusterPages: [][]types.DBCluster{{cl}},
		clusterSnapshots: [][]types.DBClusterSnapshot{
			{{DBClusterIdentifier: awssdk.String("aurora"), SnapshotCreateTime: &tSnapOld}},
			{{DBClusterIdentifier: awssdk.String("aurora"), SnapshotCreateTime: &tSnapNew}},
		},
	}
	h := newHarness(config.Default())
	if err := collectRDS(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	const k = "rds.db_cluster|" + rdsCluster + "|"
	h.assertFacts(t, map[string]any{
		k + "multi_az": true, k + "backup.retention_days": float64(14), k + "backup.pitr_enabled": true,
		k + "deletion_protection": true, k + "read_replicas.count": float64(2), k + "storage_encrypted": true,
		k + "engine": "aurora-postgresql", k + "latest_restorable_time": "2026-05-31T23:55:00Z",
		k + "snapshot.latest_at": "2026-05-30T03:00:00Z",
	})
}

func TestRDSPermissionGapsContinue(t *testing.T) {
	api := &fakeRDS{
		instances:    [][]types.DBInstance{{goodInstance()}},
		errClusters:  accessDenied("AccessDenied"),
		errSnapshots: accessDenied("AccessDenied"),
	}
	h := newHarness(config.Default())
	if err := collectRDS(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	v := h.values()
	if _, ok := v["rds.db_instance|"+rdsGood+"|engine"]; !ok {
		t.Error("instances must still be collected after a denied call elsewhere")
	}
	if _, ok := v["rds.db_instance|"+rdsGood+"|snapshot.latest_at"]; ok {
		t.Error("unknown snapshot state must be omitted, not reported as null")
	}
	var ops []any
	for _, g := range h.gaps() {
		ops = append(ops, g["operation"])
	}
	if len(ops) != 2 {
		t.Fatalf("want 2 gaps (DescribeDBClusters, DescribeDBSnapshots), got %v", ops)
	}
}

func TestRDSDeniedInstancesStillCollectsClusters(t *testing.T) {
	api := &fakeRDS{
		errInstances:    accessDenied("AccessDenied"),
		clusterPages:    [][]types.DBCluster{{{DBClusterArn: awssdk.String(rdsCluster), DBClusterIdentifier: awssdk.String("aurora")}}},
		errClusterSnaps: accessDenied("AccessDenied"),
	}
	h := newHarness(config.Default())
	if err := collectRDS(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.values()["rds.db_cluster|"+rdsCluster+"|engine"]; !ok {
		t.Error("cluster facts expected")
	}
	if len(h.gaps()) != 2 {
		t.Errorf("want gaps for instances and cluster snapshots, got %v", h.gaps())
	}
}

func TestRDSHardErrorsAreReturned(t *testing.T) {
	boom := errors.New("boom")
	cases := map[string]*fakeRDS{
		"instances":         {errInstances: boom},
		"clusters":          {errClusters: boom},
		"snapshots":         {errSnapshots: boom},
		"cluster snapshots": {errClusterSnaps: boom},
	}
	for name, api := range cases {
		h := newHarness(config.Default())
		if err := collectRDS(context.Background(), api, h.e); !errors.Is(err, boom) {
			t.Errorf("%s: want boom, got %v", name, err)
		}
	}
}
