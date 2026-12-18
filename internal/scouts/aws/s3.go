package aws

import (
	"context"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/s3control"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// s3API is the read-only slice of the S3 API the scout uses.
type s3API interface {
	ListBuckets(ctx context.Context, in *s3.ListBucketsInput, opts ...func(*s3.Options)) (*s3.ListBucketsOutput, error)
	GetBucketVersioning(ctx context.Context, in *s3.GetBucketVersioningInput, opts ...func(*s3.Options)) (*s3.GetBucketVersioningOutput, error)
	GetPublicAccessBlock(ctx context.Context, in *s3.GetPublicAccessBlockInput, opts ...func(*s3.Options)) (*s3.GetPublicAccessBlockOutput, error)
	GetBucketLifecycleConfiguration(ctx context.Context, in *s3.GetBucketLifecycleConfigurationInput, opts ...func(*s3.Options)) (*s3.GetBucketLifecycleConfigurationOutput, error)
	GetBucketEncryption(ctx context.Context, in *s3.GetBucketEncryptionInput, opts ...func(*s3.Options)) (*s3.GetBucketEncryptionOutput, error)
	GetObjectLockConfiguration(ctx context.Context, in *s3.GetObjectLockConfigurationInput, opts ...func(*s3.Options)) (*s3.GetObjectLockConfigurationOutput, error)
}

// s3controlAPI is the account-level S3 API.
type s3controlAPI interface {
	GetPublicAccessBlock(ctx context.Context, in *s3control.GetPublicAccessBlockInput, opts ...func(*s3control.Options)) (*s3control.GetPublicAccessBlockOutput, error)
}

// probe says what an S3 configuration lookup revealed.
type probe int

const (
	probePresent probe = iota // the call succeeded
	probeAbsent               // the service says nothing is configured
	probeUnknown              // denied: nothing can be claimed
)

// classify maps a configuration lookup error to a probe result. absent lists
// the error codes S3 uses for "not configured".
func classify(e *emitter, op string, err error, absent ...string) (probe, error) {
	if err == nil {
		return probePresent, nil
	}
	if isCode(err, absent...) {
		return probeAbsent, nil
	}
	return probeUnknown, e.fail("s3", op, err)
}

var pabKeys = [4]string{
	"public_access_block.block_public_acls", "public_access_block.block_public_policy",
	"public_access_block.ignore_public_acls", "public_access_block.restrict_public_buckets",
}

func emitPAB(e *emitter, r contracts.ResourceRef, flags [4]bool, source string) {
	for i, k := range pabKeys {
		e.fact(r, k, flags[i], source)
	}
}

func collectS3(ctx context.Context, api s3API, e *emitter) error {
	p := s3.NewListBucketsPaginator(api, &s3.ListBucketsInput{BucketRegion: awssdk.String(e.region)})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return e.fail("s3", "ListBuckets", err)
		}
		for _, b := range out.Buckets {
			if err := s3Bucket(ctx, api, e, awssdk.ToString(b.Name)); err != nil {
				return err
			}
		}
	}
	return nil
}

func s3Bucket(ctx context.Context, api s3API, e *emitter, name string) error {
	r := e.ref("s3.bucket", "arn:aws:s3:::"+name, nil)
	bucket := awssdk.String(name)

	v, err := api.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: bucket})
	if st, err := classify(e, "GetBucketVersioning", err); err != nil {
		return err
	} else if st == probePresent {
		status := "Disabled"
		if v.Status != "" {
			status = string(v.Status)
		}
		e.fact(r, "versioning.status", status, "aws:s3:GetBucketVersioning")
	}

	pb, err := api.GetPublicAccessBlock(ctx, &s3.GetPublicAccessBlockInput{Bucket: bucket})
	st, err := classify(e, "GetPublicAccessBlock", err, "NoSuchPublicAccessBlockConfiguration")
	if err != nil {
		return err
	}
	if st == probePresent {
		c := pb.PublicAccessBlockConfiguration
		emitPAB(e, r, [4]bool{
			awssdk.ToBool(c.BlockPublicAcls), awssdk.ToBool(c.BlockPublicPolicy),
			awssdk.ToBool(c.IgnorePublicAcls), awssdk.ToBool(c.RestrictPublicBuckets),
		}, "aws:s3:GetPublicAccessBlock")
	}
	if st == probeAbsent {
		emitPAB(e, r, [4]bool{}, "aws:s3:GetPublicAccessBlock")
	}

	lc, err := api.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{Bucket: bucket})
	st, err = classify(e, "GetBucketLifecycleConfiguration", err, "NoSuchLifecycleConfiguration")
	if err != nil {
		return err
	}
	if st == probePresent {
		e.fact(r, "lifecycle.rules_count", len(lc.Rules), "aws:s3:GetBucketLifecycleConfiguration")
	}
	if st == probeAbsent {
		e.fact(r, "lifecycle.rules_count", 0, "aws:s3:GetBucketLifecycleConfiguration")
	}

	_, err = api.GetBucketEncryption(ctx, &s3.GetBucketEncryptionInput{Bucket: bucket})
	st, err = classify(e, "GetBucketEncryption", err, "ServerSideEncryptionConfigurationNotFoundError")
	if err != nil {
		return err
	}
	if st != probeUnknown {
		e.fact(r, "encryption.enabled", st == probePresent, "aws:s3:GetBucketEncryption")
	}

	ol, err := api.GetObjectLockConfiguration(ctx, &s3.GetObjectLockConfigurationInput{Bucket: bucket})
	st, err = classify(e, "GetObjectLockConfiguration", err, "ObjectLockConfigurationNotFoundError")
	if err != nil {
		return err
	}
	if st == probePresent {
		e.fact(r, "object_lock.enabled", ol.ObjectLockConfiguration.ObjectLockEnabled == types.ObjectLockEnabledEnabled, "aws:s3:GetObjectLockConfiguration")
	}
	if st == probeAbsent {
		e.fact(r, "object_lock.enabled", false, "aws:s3:GetObjectLockConfiguration")
	}
	return nil
}

func collectS3Account(ctx context.Context, api s3controlAPI, e *emitter) error {
	if e.account == "" {
		return nil
	}
	out, err := api.GetPublicAccessBlock(ctx, &s3control.GetPublicAccessBlockInput{AccountId: awssdk.String(e.account)})
	st, err := classify(e, "GetAccountPublicAccessBlock", err, "NoSuchPublicAccessBlockConfiguration")
	if err != nil {
		return err
	}
	r := e.ref("s3.account", e.account, nil)
	const src = "aws:s3control:GetPublicAccessBlock"
	if st == probePresent {
		c := out.PublicAccessBlockConfiguration
		emitPAB(e, r, [4]bool{
			awssdk.ToBool(c.BlockPublicAcls), awssdk.ToBool(c.BlockPublicPolicy),
			awssdk.ToBool(c.IgnorePublicAcls), awssdk.ToBool(c.RestrictPublicBuckets),
		}, src)
	}
	if st == probeAbsent {
		emitPAB(e, r, [4]bool{}, src)
	}
	return nil
}
