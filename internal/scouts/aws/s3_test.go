package aws

import (
	"context"
	"errors"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/s3control"
	cptypes "github.com/aws/aws-sdk-go-v2/service/s3control/types"

	"github.com/Silkenmeerkat/timmy/internal/config"
)

type fakeS3 struct {
	buckets   [][]types.Bucket
	listErr   error
	listInput *s3.ListBucketsInput

	versioning map[string]*s3.GetBucketVersioningOutput
	pab        map[string]*types.PublicAccessBlockConfiguration
	lifecycle  map[string][]types.LifecycleRule
	encrypted  map[string]bool
	lock       map[string]bool
	// errs[op+"/"+bucket] overrides the call result with an error.
	errs map[string]error
}

func (f *fakeS3) ListBuckets(_ context.Context, in *s3.ListBucketsInput, _ ...func(*s3.Options)) (*s3.ListBucketsOutput, error) {
	f.listInput = in
	i := page(in.ContinuationToken)
	return &s3.ListBucketsOutput{Buckets: at(f.buckets, i), ContinuationToken: next(i, len(f.buckets))}, f.listErr
}

func (f *fakeS3) GetBucketVersioning(_ context.Context, in *s3.GetBucketVersioningInput, _ ...func(*s3.Options)) (*s3.GetBucketVersioningOutput, error) {
	if err := f.errs["GetBucketVersioning/"+*in.Bucket]; err != nil {
		return nil, err
	}
	if v := f.versioning[*in.Bucket]; v != nil {
		return v, nil
	}
	return &s3.GetBucketVersioningOutput{}, nil
}

func (f *fakeS3) GetPublicAccessBlock(_ context.Context, in *s3.GetPublicAccessBlockInput, _ ...func(*s3.Options)) (*s3.GetPublicAccessBlockOutput, error) {
	if err := f.errs["GetPublicAccessBlock/"+*in.Bucket]; err != nil {
		return nil, err
	}
	c := f.pab[*in.Bucket]
	if c == nil {
		c = &types.PublicAccessBlockConfiguration{}
	}
	return &s3.GetPublicAccessBlockOutput{PublicAccessBlockConfiguration: c}, nil
}

func (f *fakeS3) GetBucketLifecycleConfiguration(_ context.Context, in *s3.GetBucketLifecycleConfigurationInput, _ ...func(*s3.Options)) (*s3.GetBucketLifecycleConfigurationOutput, error) {
	if err := f.errs["GetBucketLifecycleConfiguration/"+*in.Bucket]; err != nil {
		return nil, err
	}
	return &s3.GetBucketLifecycleConfigurationOutput{Rules: f.lifecycle[*in.Bucket]}, nil
}

func (f *fakeS3) GetBucketEncryption(_ context.Context, in *s3.GetBucketEncryptionInput, _ ...func(*s3.Options)) (*s3.GetBucketEncryptionOutput, error) {
	if err := f.errs["GetBucketEncryption/"+*in.Bucket]; err != nil {
		return nil, err
	}
	return &s3.GetBucketEncryptionOutput{ServerSideEncryptionConfiguration: &types.ServerSideEncryptionConfiguration{
		Rules: []types.ServerSideEncryptionRule{{}},
	}}, nil
}

func (f *fakeS3) GetObjectLockConfiguration(_ context.Context, in *s3.GetObjectLockConfigurationInput, _ ...func(*s3.Options)) (*s3.GetObjectLockConfigurationOutput, error) {
	if err := f.errs["GetObjectLockConfiguration/"+*in.Bucket]; err != nil {
		return nil, err
	}
	status := types.ObjectLockEnabled("")
	if f.lock[*in.Bucket] {
		status = types.ObjectLockEnabledEnabled
	}
	return &s3.GetObjectLockConfigurationOutput{ObjectLockConfiguration: &types.ObjectLockConfiguration{ObjectLockEnabled: status}}, nil
}

func bucket(name string) types.Bucket { return types.Bucket{Name: awssdk.String(name)} }

func pab(all bool) *types.PublicAccessBlockConfiguration {
	return &types.PublicAccessBlockConfiguration{
		BlockPublicAcls: awssdk.Bool(all), BlockPublicPolicy: awssdk.Bool(all),
		IgnorePublicAcls: awssdk.Bool(all), RestrictPublicBuckets: awssdk.Bool(all),
	}
}

func s3facts(name string, versioning string, pabv bool, rules int, enc, lock bool) map[string]any {
	k := "s3.bucket|arn:aws:s3:::" + name + "|"
	return map[string]any{
		k + "versioning.status":                     versioning,
		k + "public_access_block.block_public_acls": pabv, k + "public_access_block.block_public_policy": pabv,
		k + "public_access_block.ignore_public_acls": pabv, k + "public_access_block.restrict_public_buckets": pabv,
		k + "lifecycle.rules_count": float64(rules), k + "encryption.enabled": enc, k + "object_lock.enabled": lock,
	}
}

func merge(ms ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, m := range ms {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func TestS3GoodAndBadBucketsAcrossPages(t *testing.T) {
	api := &fakeS3{
		buckets: [][]types.Bucket{{bucket("good")}, {bucket("bad"), bucket("paused")}},
		versioning: map[string]*s3.GetBucketVersioningOutput{
			"good":   {Status: types.BucketVersioningStatusEnabled},
			"paused": {Status: types.BucketVersioningStatusSuspended},
			"bad":    {},
		},
		pab:       map[string]*types.PublicAccessBlockConfiguration{"good": pab(true), "paused": pab(true)},
		lifecycle: map[string][]types.LifecycleRule{"good": {{}, {}}, "paused": {{}}},
		lock:      map[string]bool{"good": true},
		errs: map[string]error{
			"GetPublicAccessBlock/bad":            accessDenied("NoSuchPublicAccessBlockConfiguration"),
			"GetBucketLifecycleConfiguration/bad": accessDenied("NoSuchLifecycleConfiguration"),
			"GetBucketEncryption/bad":             accessDenied("ServerSideEncryptionConfigurationNotFoundError"),
			"GetObjectLockConfiguration/bad":      accessDenied("ObjectLockConfigurationNotFoundError"),
			"GetBucketEncryption/paused":          accessDenied("ServerSideEncryptionConfigurationNotFoundError"),
			"GetObjectLockConfiguration/paused":   accessDenied("ObjectLockConfigurationNotFoundError"),
		},
	}
	h := newHarness(config.Default())
	if err := collectS3(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	h.assertFacts(t, merge(
		s3facts("good", "Enabled", true, 2, true, true),
		s3facts("bad", "Disabled", false, 0, false, false),
		s3facts("paused", "Suspended", true, 1, false, false),
	))
	if awssdk.ToString(api.listInput.BucketRegion) != "eu-west-1" {
		t.Errorf("BucketRegion filter = %v", api.listInput.BucketRegion)
	}
	if len(h.gaps()) != 0 {
		t.Errorf("absent configurations are findings, not permission gaps: %v", h.gaps())
	}
}

func TestS3ProbeDeniedOmitsOnlyThatFact(t *testing.T) {
	ops := []string{"GetBucketVersioning", "GetPublicAccessBlock", "GetBucketLifecycleConfiguration", "GetBucketEncryption", "GetObjectLockConfiguration"}
	for _, op := range ops {
		api := &fakeS3{
			buckets:    [][]types.Bucket{{bucket("b")}},
			versioning: map[string]*s3.GetBucketVersioningOutput{"b": {Status: types.BucketVersioningStatusEnabled}},
			pab:        map[string]*types.PublicAccessBlockConfiguration{"b": pab(true)},
			errs:       map[string]error{op + "/b": accessDenied("AccessDenied")},
		}
		h := newHarness(config.Default())
		if err := collectS3(context.Background(), api, h.e); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		want := s3facts("b", "Enabled", true, 0, true, false)
		prefixes := map[string][]string{
			"GetBucketVersioning":             {"versioning.status"},
			"GetPublicAccessBlock":            {"public_access_block.block_public_acls", "public_access_block.block_public_policy", "public_access_block.ignore_public_acls", "public_access_block.restrict_public_buckets"},
			"GetBucketLifecycleConfiguration": {"lifecycle.rules_count"},
			"GetBucketEncryption":             {"encryption.enabled"},
			"GetObjectLockConfiguration":      {"object_lock.enabled"},
		}
		for _, key := range prefixes[op] {
			delete(want, "s3.bucket|arn:aws:s3:::b|"+key)
		}
		h.assertFacts(t, want)
		if g := h.gaps(); len(g) != 1 || g[0]["operation"] != op {
			t.Errorf("%s: gaps = %v", op, g)
		}
	}
}

func TestS3ListDeniedAndErrors(t *testing.T) {
	h := newHarness(config.Default())
	if err := collectS3(context.Background(), &fakeS3{listErr: accessDenied("AccessDenied")}, h.e); err != nil {
		t.Fatal(err)
	}
	if len(h.facts) != 0 || len(h.gaps()) != 1 || h.gaps()[0]["operation"] != "ListBuckets" {
		t.Errorf("denied list: facts=%v gaps=%v", h.facts, h.gaps())
	}
	boom := errors.New("boom")
	if err := collectS3(context.Background(), &fakeS3{listErr: boom}, h.e); !errors.Is(err, boom) {
		t.Errorf("list error not returned: %v", err)
	}
	for _, op := range []string{"GetBucketVersioning", "GetPublicAccessBlock", "GetBucketLifecycleConfiguration", "GetBucketEncryption", "GetObjectLockConfiguration"} {
		api := &fakeS3{buckets: [][]types.Bucket{{bucket("b")}}, errs: map[string]error{op + "/b": boom}}
		if err := collectS3(context.Background(), api, newHarness(config.Default()).e); !errors.Is(err, boom) {
			t.Errorf("%s error not returned: %v", op, err)
		}
	}
}

type fakeS3Control struct {
	cfg  *cptypes.PublicAccessBlockConfiguration
	err  error
	gotA string
}

func (f *fakeS3Control) GetPublicAccessBlock(_ context.Context, in *s3control.GetPublicAccessBlockInput, _ ...func(*s3control.Options)) (*s3control.GetPublicAccessBlockOutput, error) {
	f.gotA = awssdk.ToString(in.AccountId)
	return &s3control.GetPublicAccessBlockOutput{PublicAccessBlockConfiguration: f.cfg}, f.err
}

func TestS3AccountPublicAccessBlock(t *testing.T) {
	on := awssdk.Bool(true)
	api := &fakeS3Control{cfg: &cptypes.PublicAccessBlockConfiguration{BlockPublicAcls: on, BlockPublicPolicy: on, IgnorePublicAcls: awssdk.Bool(false)}}
	h := newHarness(config.Default())
	if err := collectS3Account(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	k := "s3.account|111111111111|public_access_block."
	h.assertFacts(t, map[string]any{
		k + "block_public_acls": true, k + "block_public_policy": true,
		k + "ignore_public_acls": false, k + "restrict_public_buckets": false,
	})
	if api.gotA != "111111111111" {
		t.Errorf("account id sent: %q", api.gotA)
	}
}

func TestS3AccountAbsentDeniedAndErrors(t *testing.T) {
	h := newHarness(config.Default())
	if err := collectS3Account(context.Background(), &fakeS3Control{err: accessDenied("NoSuchPublicAccessBlockConfiguration")}, h.e); err != nil {
		t.Fatal(err)
	}
	if v := h.values()["s3.account|111111111111|public_access_block.block_public_acls"]; v != false || len(h.facts) != 4 {
		t.Errorf("absent account config means all four flags false: %v", h.values())
	}

	h = newHarness(config.Default())
	if err := collectS3Account(context.Background(), &fakeS3Control{err: accessDenied("AccessDenied")}, h.e); err != nil || len(h.facts) != 0 || len(h.gaps()) != 1 {
		t.Errorf("denied: err=%v facts=%d gaps=%v", err, len(h.facts), h.gaps())
	}

	boom := errors.New("boom")
	if err := collectS3Account(context.Background(), &fakeS3Control{err: boom}, newHarness(config.Default()).e); !errors.Is(err, boom) {
		t.Errorf("want boom, got %v", err)
	}

	h = newHarness(config.Default())
	h.e.account = ""
	api := &fakeS3Control{}
	if err := collectS3Account(context.Background(), api, h.e); err != nil || len(h.facts) != 0 || api.gotA != "" {
		t.Error("unknown account id: nothing to ask s3control, nothing emitted")
	}
}
