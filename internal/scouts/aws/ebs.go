package aws

import (
	"context"
	"strings"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
)

// ebsAPI is the read-only slice of the EC2 API used for volumes.
type ebsAPI interface {
	DescribeVolumes(ctx context.Context, in *ec2.DescribeVolumesInput, opts ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error)
	DescribeSnapshots(ctx context.Context, in *ec2.DescribeSnapshotsInput, opts ...func(*ec2.Options)) (*ec2.DescribeSnapshotsOutput, error)
}

// backupAPI is the read-only slice of AWS Backup the scout uses.
type backupAPI interface {
	ListBackupPlans(ctx context.Context, in *backup.ListBackupPlansInput, opts ...func(*backup.Options)) (*backup.ListBackupPlansOutput, error)
	ListBackupSelections(ctx context.Context, in *backup.ListBackupSelectionsInput, opts ...func(*backup.Options)) (*backup.ListBackupSelectionsOutput, error)
	GetBackupSelection(ctx context.Context, in *backup.GetBackupSelectionInput, opts ...func(*backup.Options)) (*backup.GetBackupSelectionOutput, error)
}

func collectEBS(ctx context.Context, api ebsAPI, bk backupAPI, e *emitter) error {
	snaps, err := volumeSnapshots(ctx, api, e)
	if err != nil {
		return err
	}
	patterns, patternsKnown, err := backupPatterns(ctx, bk, e)
	if err != nil {
		return err
	}
	p := ec2.NewDescribeVolumesPaginator(api, &ec2.DescribeVolumesInput{})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return e.fail("ec2", "DescribeVolumes", err)
		}
		for _, v := range out.Volumes {
			tags := map[string]string{}
			for _, t := range v.Tags {
				tags[awssdk.ToString(t.Key)] = awssdk.ToString(t.Value)
			}
			id := e.arn("volume", awssdk.ToString(v.VolumeId))
			r := e.ref("ebs.volume", id, tags)
			e.fact(r, "attached", len(v.Attachments) > 0, "aws:ec2:DescribeVolumes")
			if snaps.known {
				var latest any
				if t, ok := snaps.at[awssdk.ToString(v.VolumeId)]; ok {
					latest = rfc3339(t)
				}
				e.fact(r, "snapshot.latest_at", latest, "aws:ec2:DescribeSnapshots")
			}
			if patternsKnown {
				e.fact(r, "backup.covered", covered(patterns, id), "aws:backup:GetBackupSelection")
			}
		}
	}
	return nil
}

func volumeSnapshots(ctx context.Context, api ebsAPI, e *emitter) (latestTimes, error) {
	l := latestTimes{at: map[string]time.Time{}}
	p := ec2.NewDescribeSnapshotsPaginator(api, &ec2.DescribeSnapshotsInput{OwnerIds: []string{"self"}})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return latestTimes{}, e.fail("ec2", "DescribeSnapshots", err)
		}
		for _, s := range out.Snapshots {
			l.note(awssdk.ToString(s.VolumeId), s.StartTime)
		}
	}
	l.known = true
	return l, nil
}

// backupPatterns returns the resource ARN patterns of every AWS Backup
// selection. known is false when any listing was denied.
func backupPatterns(ctx context.Context, bk backupAPI, e *emitter) (patterns []string, known bool, err error) {
	plans := backup.NewListBackupPlansPaginator(bk, &backup.ListBackupPlansInput{})
	for plans.HasMorePages() {
		out, err := plans.NextPage(ctx)
		if err != nil {
			return nil, false, e.fail("backup", "ListBackupPlans", err)
		}
		for _, plan := range out.BackupPlansList {
			sels := backup.NewListBackupSelectionsPaginator(bk, &backup.ListBackupSelectionsInput{BackupPlanId: plan.BackupPlanId})
			for sels.HasMorePages() {
				so, err := sels.NextPage(ctx)
				if err != nil {
					return nil, false, e.fail("backup", "ListBackupSelections", err)
				}
				for _, s := range so.BackupSelectionsList {
					g, err := bk.GetBackupSelection(ctx, &backup.GetBackupSelectionInput{BackupPlanId: plan.BackupPlanId, SelectionId: s.SelectionId})
					if err != nil {
						return nil, false, e.fail("backup", "GetBackupSelection", err)
					}
					patterns = append(patterns, g.BackupSelection.Resources...)
				}
			}
		}
	}
	return patterns, true, nil
}

func covered(patterns []string, arn string) bool {
	for _, p := range patterns {
		if wildcardMatch(p, arn) {
			return true
		}
	}
	return false
}

// wildcardMatch reports whether s matches pattern, where "*" matches any run
// of characters (AWS Backup resource selection semantics).
func wildcardMatch(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	rest, ok := strings.CutPrefix(s, parts[0])
	if !ok {
		return false
	}
	last := parts[len(parts)-1]
	for _, mid := range parts[1 : len(parts)-1] {
		i := strings.Index(rest, mid)
		if i < 0 {
			return false
		}
		rest = rest[i+len(mid):]
	}
	return strings.HasSuffix(rest, last)
}
