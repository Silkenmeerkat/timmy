package aws

import (
	"context"
	"errors"
	"testing"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	bktypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/Silkenmeerkat/timmy/internal/config"
)

type fakeEBS struct {
	volumes            [][]types.Volume
	snaps              [][]types.Snapshot
	errVolumes, errSnp error
	snapInput          *ec2.DescribeSnapshotsInput
}

func (f *fakeEBS) DescribeVolumes(_ context.Context, in *ec2.DescribeVolumesInput, _ ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error) {
	i := page(in.NextToken)
	return &ec2.DescribeVolumesOutput{Volumes: at(f.volumes, i), NextToken: next(i, len(f.volumes))}, f.errVolumes
}

func (f *fakeEBS) DescribeSnapshots(_ context.Context, in *ec2.DescribeSnapshotsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSnapshotsOutput, error) {
	f.snapInput = in
	i := page(in.NextToken)
	return &ec2.DescribeSnapshotsOutput{Snapshots: at(f.snaps, i), NextToken: next(i, len(f.snaps))}, f.errSnp
}

type fakeBackup struct {
	plans                    [][]bktypes.BackupPlansListMember
	selections               map[string][][]bktypes.BackupSelectionsListMember // plan id -> pages
	resources                map[string][]string                               // selection id -> patterns
	errPlans, errSel, errGet error
}

func (f *fakeBackup) ListBackupPlans(_ context.Context, in *backup.ListBackupPlansInput, _ ...func(*backup.Options)) (*backup.ListBackupPlansOutput, error) {
	i := page(in.NextToken)
	return &backup.ListBackupPlansOutput{BackupPlansList: at(f.plans, i), NextToken: next(i, len(f.plans))}, f.errPlans
}

func (f *fakeBackup) ListBackupSelections(_ context.Context, in *backup.ListBackupSelectionsInput, _ ...func(*backup.Options)) (*backup.ListBackupSelectionsOutput, error) {
	pages := f.selections[*in.BackupPlanId]
	i := page(in.NextToken)
	return &backup.ListBackupSelectionsOutput{BackupSelectionsList: at(pages, i), NextToken: next(i, len(pages))}, f.errSel
}

func (f *fakeBackup) GetBackupSelection(_ context.Context, in *backup.GetBackupSelectionInput, _ ...func(*backup.Options)) (*backup.GetBackupSelectionOutput, error) {
	return &backup.GetBackupSelectionOutput{BackupSelection: &bktypes.BackupSelection{Resources: f.resources[*in.SelectionId]}}, f.errGet
}

const volPrefix = "arn:aws:ec2:eu-west-1:111111111111:volume/"

func vol(id string, attached bool) types.Volume {
	v := types.Volume{VolumeId: awssdk.String(id), Tags: []types.Tag{{Key: awssdk.String("env"), Value: awssdk.String("qa")}}}
	if attached {
		v.Attachments = []types.VolumeAttachment{{InstanceId: awssdk.String("i-1")}}
	}
	return v
}

func TestEBSVolumes(t *testing.T) {
	t1 := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 5, 20, 0, 0, 0, 0, time.UTC)
	ebs := &fakeEBS{
		volumes: [][]types.Volume{{vol("vol-a", true)}, {vol("vol-b", false), vol("vol-c", true)}},
		snaps: [][]types.Snapshot{
			{{VolumeId: awssdk.String("vol-a"), StartTime: &t1}},
			{{VolumeId: awssdk.String("vol-a"), StartTime: &t2}, {VolumeId: awssdk.String("vol-z"), StartTime: &t2}, {VolumeId: awssdk.String("vol-c")}},
		},
	}
	bk := &fakeBackup{
		plans: [][]bktypes.BackupPlansListMember{{{BackupPlanId: awssdk.String("p1")}}, {{BackupPlanId: awssdk.String("p2")}}},
		selections: map[string][][]bktypes.BackupSelectionsListMember{
			"p1": {{{SelectionId: awssdk.String("s1")}}, {{SelectionId: awssdk.String("s2")}}},
			"p2": {{{SelectionId: awssdk.String("s3")}}},
		},
		resources: map[string][]string{
			"s1": {"arn:aws:rds:*:*:db:*"},
			"s2": {volPrefix + "vol-a"},
			"s3": {"arn:aws:ec2:*:*:volume/vol-c*"},
		},
	}
	h := newHarness(config.Default())
	if err := collectEBS(context.Background(), ebs, bk, h.e); err != nil {
		t.Fatal(err)
	}
	a, b, c := "ebs.volume|"+volPrefix+"vol-a|", "ebs.volume|"+volPrefix+"vol-b|", "ebs.volume|"+volPrefix+"vol-c|"
	h.assertFacts(t, map[string]any{
		a + "attached": true, a + "snapshot.latest_at": "2026-05-20T00:00:00Z", a + "backup.covered": true,
		b + "attached": false, b + "snapshot.latest_at": nil, b + "backup.covered": false,
		c + "attached": true, c + "snapshot.latest_at": nil, c + "backup.covered": true,
	})
	if len(ebs.snapInput.OwnerIds) != 1 || ebs.snapInput.OwnerIds[0] != "self" {
		t.Errorf("snapshots must be limited to our own: %v", ebs.snapInput.OwnerIds)
	}
}

func TestEBSPermissionGapsOmitUnknownFacts(t *testing.T) {
	denied := accessDenied("AccessDenied")
	cases := map[string]struct {
		ebs  *fakeEBS
		bk   *fakeBackup
		omit string // fact key that must be absent
		op   string
	}{
		"snapshots": {&fakeEBS{errSnp: denied}, &fakeBackup{}, "snapshot.latest_at", "DescribeSnapshots"},
		"plans":     {&fakeEBS{}, &fakeBackup{errPlans: denied}, "backup.covered", "ListBackupPlans"},
		"selections": {&fakeEBS{}, &fakeBackup{plans: [][]bktypes.BackupPlansListMember{{{BackupPlanId: awssdk.String("p")}}}, errSel: denied},
			"backup.covered", "ListBackupSelections"},
		"get": {&fakeEBS{}, &fakeBackup{
			plans:      [][]bktypes.BackupPlansListMember{{{BackupPlanId: awssdk.String("p")}}},
			selections: map[string][][]bktypes.BackupSelectionsListMember{"p": {{{SelectionId: awssdk.String("s")}}}}, errGet: denied},
			"backup.covered", "GetBackupSelection"},
	}
	for name, c := range cases {
		c.ebs.volumes = [][]types.Volume{{vol("vol-a", true)}}
		h := newHarness(config.Default())
		if err := collectEBS(context.Background(), c.ebs, c.bk, h.e); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		v := h.values()
		if _, ok := v["ebs.volume|"+volPrefix+"vol-a|"+c.omit]; ok {
			t.Errorf("%s: %s must be omitted when unknown", name, c.omit)
		}
		if v["ebs.volume|"+volPrefix+"vol-a|attached"] != true {
			t.Errorf("%s: other facts still expected", name)
		}
		if g := h.gaps(); len(g) != 1 || g[0]["operation"] != c.op {
			t.Errorf("%s: gaps %v", name, g)
		}
	}
}

func TestEBSVolumesDeniedAndErrors(t *testing.T) {
	h := newHarness(config.Default())
	if err := collectEBS(context.Background(), &fakeEBS{errVolumes: accessDenied("UnauthorizedOperation")}, &fakeBackup{}, h.e); err != nil || len(h.facts) != 0 {
		t.Errorf("denied volumes: %v %v", err, h.facts)
	}
	boom := errors.New("boom")
	plan := [][]bktypes.BackupPlansListMember{{{BackupPlanId: awssdk.String("p")}}}
	sel := map[string][][]bktypes.BackupSelectionsListMember{"p": {{{SelectionId: awssdk.String("s")}}}}
	for name, c := range map[string]struct {
		e *fakeEBS
		b *fakeBackup
	}{
		"volumes":    {&fakeEBS{errVolumes: boom}, &fakeBackup{}},
		"snapshots":  {&fakeEBS{errSnp: boom}, &fakeBackup{}},
		"plans":      {&fakeEBS{}, &fakeBackup{errPlans: boom}},
		"selections": {&fakeEBS{}, &fakeBackup{plans: plan, errSel: boom}},
		"get":        {&fakeEBS{}, &fakeBackup{plans: plan, selections: sel, errGet: boom}},
	} {
		if err := collectEBS(context.Background(), c.e, c.b, newHarness(config.Default()).e); !errors.Is(err, boom) {
			t.Errorf("%s: want boom, got %v", name, err)
		}
	}
}

func TestWildcardMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, s string
		want       bool
	}{
		{"abc", "abc", true}, {"abc", "abd", false}, {"*", "anything", true}, {"a*c", "abbc", true},
		{"a*c", "abbd", false}, {"a*", "a", true}, {"*c", "abc", true}, {"*c", "abd", false},
		{"a*b*c", "aXbYc", true}, {"a*b*c", "aXcYb", false}, {"", "", true}, {"", "a", false},
		{"arn:*:volume/*", "arn:aws:ec2:r:a:volume/v", true},
		// a "*" may match nothing, and the scan must advance past each middle part
		{"a*b*c", "abc", true}, {"a*bc*bc", "abcbc", true}, {"a*bc*bc", "abc", false},
	} {
		if got := wildcardMatch(c.pattern, c.s); got != c.want {
			t.Errorf("wildcardMatch(%q,%q) = %v, want %v", c.pattern, c.s, got, c.want)
		}
	}
}

func TestEBSEnvironmentFromTags(t *testing.T) {
	h := newHarness(config.Default())
	if err := collectEBS(context.Background(), &fakeEBS{volumes: [][]types.Volume{{vol("vol-a", true)}}}, &fakeBackup{}, h.e); err != nil {
		t.Fatal(err)
	}
	if got := h.facts[0].Resource.Environment; got != "qa" {
		t.Errorf("environment = %q", got)
	}
}
