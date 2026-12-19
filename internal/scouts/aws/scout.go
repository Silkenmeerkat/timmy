package aws

import (
	"context"
	"errors"
	"fmt"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3control"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

func init() {
	scout.Register("aws", func(cfg config.Config, env scout.Env) (scout.Scout, error) { return New(cfg, env) })
}

// stsAPI identifies the account being scanned. GetCallerIdentity needs no IAM
// permission.
type stsAPI interface {
	GetCallerIdentity(ctx context.Context, in *sts.GetCallerIdentityInput, opts ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error)
}

// ec2API is every EC2 call the scout makes.
type ec2API interface {
	instancesAPI
	ebsAPI
	networkAPI
}

// clients holds one narrow client per service for one region.
type clients struct {
	sts         stsAPI
	rds         rdsAPI
	s3          s3API
	s3control   s3controlAPI
	asg         asgAPI
	ec2         ec2API
	backup      backupAPI
	elasticache elasticacheAPI
	acm         acmAPI
	route53     route53API
	cloudwatch  cloudwatchAPI
	iam         iamAPI
}

type clientFactory func(ctx context.Context, region string) (*clients, error)

// Scout collects Facts from AWS using read-only calls.
type Scout struct {
	cfg     config.Config
	env     scout.Env
	factory clientFactory
}

// New builds the AWS scout from configuration.
func New(cfg config.Config, env scout.Env) (*Scout, error) {
	return newScout(cfg, env, sdkFactory(cfg.Scouts.AWS))
}

func newScout(cfg config.Config, env scout.Env, f clientFactory) (*Scout, error) {
	if len(cfg.Scouts.AWS.Regions) == 0 {
		return nil, errors.New("aws scout: scouts.aws.regions must list at least one region")
	}
	return &Scout{cfg: cfg, env: env, factory: f}, nil
}

// Name returns "aws".
func (*Scout) Name() string { return "aws" }

// Collect scans every configured region. Regional services run in each
// region; global ones (IAM, Route 53, account-level S3) run once. A failing
// collector never stops the others: errors are joined and returned at the end.
func (s *Scout) Collect(ctx context.Context, emit func(contracts.Fact)) error {
	var errs []error
	for i, region := range s.cfg.Scouts.AWS.Regions {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		c, err := s.factory(ctx, region)
		if err != nil {
			errs = append(errs, fmt.Errorf("aws scout: region %s: %w", region, err))
			continue
		}
		em := &emitter{cfg: s.cfg, clock: s.env.Clock, audit: s.env.Audit, out: emit, region: region}
		if err := s.identify(ctx, c, em); err != nil {
			errs = append(errs, err)
			continue
		}
		// CloudWatch goes first: the collectors after it read its alarm listing.
		jobs := []func(context.Context) error{
			func(ctx context.Context) error { return collectCloudWatch(ctx, c.cloudwatch, em) },
			func(ctx context.Context) error { return collectRDS(ctx, c.rds, em) },
			func(ctx context.Context) error { return collectS3(ctx, c.s3, em) },
			func(ctx context.Context) error { return collectASG(ctx, c.asg, em) },
			func(ctx context.Context) error { return collectInstances(ctx, c.ec2, em) },
			func(ctx context.Context) error { return collectEBS(ctx, c.ec2, c.backup, em) },
			func(ctx context.Context) error { return collectElastiCache(ctx, c.elasticache, em) },
			func(ctx context.Context) error { return collectNetwork(ctx, c.ec2, em) },
			func(ctx context.Context) error { return collectACM(ctx, c.acm, em) },
		}
		if i == 0 {
			gl := *em
			gl.region = ""
			jobs = append(jobs,
				func(ctx context.Context) error { return collectS3Account(ctx, c.s3control, &gl) },
				func(ctx context.Context) error { return collectIAM(ctx, c.iam, &gl) },
				func(ctx context.Context) error { return collectRoute53(ctx, c.route53, &gl) },
			)
		}
		for _, job := range jobs {
			if err := ctx.Err(); err != nil {
				return errors.Join(append(errs, err)...)
			}
			if err := job(ctx); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// identify records the account id on the emitter. A denied lookup is a
// permission gap: collection continues without an account.
func (s *Scout) identify(ctx context.Context, c *clients, em *emitter) error {
	out, err := c.sts.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return em.fail("sts", "GetCallerIdentity", err)
	}
	em.account = awssdk.ToString(out.Account)
	return nil
}

// sdkFactory builds real SDK clients, honouring profile and endpoint override.
func sdkFactory(cfg config.AWSScout) clientFactory {
	return func(ctx context.Context, region string) (*clients, error) {
		opts := []func(*awsconfig.LoadOptions) error{awsconfig.WithRegion(region)}
		if cfg.Profile != "" {
			opts = append(opts, awsconfig.WithSharedConfigProfile(cfg.Profile))
		}
		ac, err := awsconfig.LoadDefaultConfig(ctx, opts...)
		if err != nil {
			return nil, err
		}
		if cfg.Endpoint != "" {
			ac.BaseEndpoint = awssdk.String(cfg.Endpoint)
		}
		return &clients{
			sts: sts.NewFromConfig(ac), rds: rds.NewFromConfig(ac),
			s3:          s3.NewFromConfig(ac, func(o *s3.Options) { o.UsePathStyle = cfg.Endpoint != "" }),
			s3control:   s3control.NewFromConfig(ac),
			asg:         autoscaling.NewFromConfig(ac),
			ec2:         ec2.NewFromConfig(ac),
			backup:      backup.NewFromConfig(ac),
			elasticache: elasticache.NewFromConfig(ac),
			acm:         acm.NewFromConfig(ac), route53: route53.NewFromConfig(ac),
			cloudwatch: cloudwatch.NewFromConfig(ac), iam: iam.NewFromConfig(ac),
		}, nil
	}
}
