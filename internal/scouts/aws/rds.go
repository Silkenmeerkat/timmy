package aws

import (
	"context"
	"errors"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/rds/types"
)

// rdsAPI is the read-only slice of the RDS API the scout uses.
type rdsAPI interface {
	DescribeDBInstances(ctx context.Context, in *rds.DescribeDBInstancesInput, opts ...func(*rds.Options)) (*rds.DescribeDBInstancesOutput, error)
	DescribeDBClusters(ctx context.Context, in *rds.DescribeDBClustersInput, opts ...func(*rds.Options)) (*rds.DescribeDBClustersOutput, error)
	DescribeDBSnapshots(ctx context.Context, in *rds.DescribeDBSnapshotsInput, opts ...func(*rds.Options)) (*rds.DescribeDBSnapshotsOutput, error)
	DescribeDBClusterSnapshots(ctx context.Context, in *rds.DescribeDBClusterSnapshotsInput, opts ...func(*rds.Options)) (*rds.DescribeDBClusterSnapshotsOutput, error)
}

// latestTimes maps a database identifier to its newest snapshot time. known is
// false when the snapshot listing was denied, so "no snapshot" is not claimed.
type latestTimes struct {
	known bool
	at    map[string]time.Time
}

func (l latestTimes) note(id string, t *time.Time) {
	if t != nil && t.After(l.at[id]) {
		l.at[id] = *t
	}
}

// rdsView is what instances and clusters have in common.
type rdsView struct {
	kind, id, dbID, alarmDim, source, snapSource string
	tags                                         map[string]string
	multiAZ, deletionProtection                  bool
	storageEncrypted                             bool
	retention                                    int32
	engine                                       string
	restorable                                   *time.Time
	replicas                                     int
}

func collectRDS(ctx context.Context, api rdsAPI, e *emitter) error {
	return errors.Join(rdsInstances(ctx, api, e), rdsClusters(ctx, api, e))
}

func rdsTags(tl []types.Tag) map[string]string {
	tags := map[string]string{}
	for _, t := range tl {
		tags[awssdk.ToString(t.Key)] = awssdk.ToString(t.Value)
	}
	return tags
}

func rdsInstances(ctx context.Context, api rdsAPI, e *emitter) error {
	snaps, err := instanceSnapshots(ctx, api, e)
	if err != nil {
		return err
	}
	p := rds.NewDescribeDBInstancesPaginator(api, &rds.DescribeDBInstancesInput{})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return e.fail("rds", "DescribeDBInstances", err)
		}
		for _, d := range out.DBInstances {
			emitRDS(e, snaps, rdsView{
				kind: "rds.db_instance", alarmDim: "DBInstanceIdentifier", id: awssdk.ToString(d.DBInstanceArn), dbID: awssdk.ToString(d.DBInstanceIdentifier),
				source: "aws:rds:DescribeDBInstances", snapSource: "aws:rds:DescribeDBSnapshots", tags: rdsTags(d.TagList),
				multiAZ: awssdk.ToBool(d.MultiAZ), deletionProtection: awssdk.ToBool(d.DeletionProtection),
				storageEncrypted: awssdk.ToBool(d.StorageEncrypted), retention: awssdk.ToInt32(d.BackupRetentionPeriod),
				engine: awssdk.ToString(d.Engine), restorable: d.LatestRestorableTime,
				replicas: len(d.ReadReplicaDBInstanceIdentifiers),
			})
		}
	}
	return nil
}

func rdsClusters(ctx context.Context, api rdsAPI, e *emitter) error {
	snaps, err := clusterSnapshots(ctx, api, e)
	if err != nil {
		return err
	}
	p := rds.NewDescribeDBClustersPaginator(api, &rds.DescribeDBClustersInput{})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return e.fail("rds", "DescribeDBClusters", err)
		}
		for _, c := range out.DBClusters {
			emitRDS(e, snaps, rdsView{
				kind: "rds.db_cluster", alarmDim: "DBClusterIdentifier", id: awssdk.ToString(c.DBClusterArn), dbID: awssdk.ToString(c.DBClusterIdentifier),
				source: "aws:rds:DescribeDBClusters", snapSource: "aws:rds:DescribeDBClusterSnapshots", tags: rdsTags(c.TagList),
				multiAZ: awssdk.ToBool(c.MultiAZ), deletionProtection: awssdk.ToBool(c.DeletionProtection),
				storageEncrypted: awssdk.ToBool(c.StorageEncrypted), retention: awssdk.ToInt32(c.BackupRetentionPeriod),
				engine: awssdk.ToString(c.Engine), restorable: c.LatestRestorableTime,
				replicas: readers(c.DBClusterMembers),
			})
		}
	}
	return nil
}

func readers(members []types.DBClusterMember) int {
	n := 0
	for _, m := range members {
		if !awssdk.ToBool(m.IsClusterWriter) {
			n++
		}
	}
	return n
}

func instanceSnapshots(ctx context.Context, api rdsAPI, e *emitter) (latestTimes, error) {
	l := latestTimes{at: map[string]time.Time{}}
	p := rds.NewDescribeDBSnapshotsPaginator(api, &rds.DescribeDBSnapshotsInput{})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return latestTimes{}, e.fail("rds", "DescribeDBSnapshots", err)
		}
		for _, s := range out.DBSnapshots {
			l.note(awssdk.ToString(s.DBInstanceIdentifier), s.SnapshotCreateTime)
		}
	}
	l.known = true
	return l, nil
}

func clusterSnapshots(ctx context.Context, api rdsAPI, e *emitter) (latestTimes, error) {
	l := latestTimes{at: map[string]time.Time{}}
	p := rds.NewDescribeDBClusterSnapshotsPaginator(api, &rds.DescribeDBClusterSnapshotsInput{})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return latestTimes{}, e.fail("rds", "DescribeDBClusterSnapshots", err)
		}
		for _, s := range out.DBClusterSnapshots {
			l.note(awssdk.ToString(s.DBClusterIdentifier), s.SnapshotCreateTime)
		}
	}
	l.known = true
	return l, nil
}

func emitRDS(e *emitter, snaps latestTimes, v rdsView) {
	r := e.ref(v.kind, v.id, v.tags)
	var restorable any
	if v.restorable != nil {
		restorable = rfc3339(*v.restorable)
	}
	e.fact(r, "multi_az", v.multiAZ, v.source)
	e.fact(r, "backup.retention_days", v.retention, v.source)
	e.fact(r, "backup.pitr_enabled", v.retention > 0 && v.restorable != nil, v.source)
	e.fact(r, "deletion_protection", v.deletionProtection, v.source)
	e.fact(r, "read_replicas.count", v.replicas, v.source)
	e.fact(r, "storage_encrypted", v.storageEncrypted, v.source)
	e.fact(r, "engine", v.engine, v.source)
	e.fact(r, "latest_restorable_time", restorable, v.source)
	e.alarmCount(r, v.alarmDim, v.dbID, "")
	if snaps.known {
		var latest any
		if t, ok := snaps.at[v.dbID]; ok {
			latest = rfc3339(t)
		}
		e.fact(r, "snapshot.latest_at", latest, v.snapSource)
	}
}
