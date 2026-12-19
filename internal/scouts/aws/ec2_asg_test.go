package aws

import (
	"context"
	"errors"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	astypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/Silkenmeerkat/timmy/internal/config"
)

type fakeASG struct {
	pages [][]astypes.AutoScalingGroup
	err   error
}

func (f *fakeASG) DescribeAutoScalingGroups(_ context.Context, in *autoscaling.DescribeAutoScalingGroupsInput, _ ...func(*autoscaling.Options)) (*autoscaling.DescribeAutoScalingGroupsOutput, error) {
	i := page(in.NextToken)
	return &autoscaling.DescribeAutoScalingGroupsOutput{AutoScalingGroups: at(f.pages, i), NextToken: next(i, len(f.pages))}, f.err
}

const (
	asgWeb = "arn:aws:autoscaling:eu-west-1:111111111111:autoScalingGroup:1:autoScalingGroupName/web"
	asgOne = "arn:aws:autoscaling:eu-west-1:111111111111:autoScalingGroup:2:autoScalingGroupName/one"
)

func TestASGFacts(t *testing.T) {
	api := &fakeASG{pages: [][]astypes.AutoScalingGroup{
		{{
			AutoScalingGroupARN: awssdk.String(asgWeb), MinSize: awssdk.Int32(2), MaxSize: awssdk.Int32(6), DesiredCapacity: awssdk.Int32(3),
			AvailabilityZones: []string{"eu-west-1a", "eu-west-1b"}, HealthCheckType: awssdk.String("ELB"),
			TargetGroupARNs: []string{"arn:tg/web"},
			Tags:            []astypes.TagDescription{{Key: awssdk.String("env"), Value: awssdk.String("prod")}},
		}},
		{{
			AutoScalingGroupARN: awssdk.String(asgOne), MinSize: awssdk.Int32(1), MaxSize: awssdk.Int32(1), DesiredCapacity: awssdk.Int32(1),
			AvailabilityZones: []string{"eu-west-1a"}, HealthCheckType: awssdk.String("EC2"),
		}},
	}}
	h := newHarness(config.Default())
	if err := collectASG(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	a, b := "ec2.autoscaling_group|"+asgWeb+"|", "ec2.autoscaling_group|"+asgOne+"|"
	h.assertFacts(t, map[string]any{
		a + "min_size": float64(2), a + "max_size": float64(6), a + "desired": float64(3),
		a + "azs": []any{"eu-west-1a", "eu-west-1b"}, a + "health_check_type": "ELB", a + "load_balancer.attached": true,
		b + "min_size": float64(1), b + "max_size": float64(1), b + "desired": float64(1),
		b + "azs": []any{"eu-west-1a"}, b + "health_check_type": "EC2", b + "load_balancer.attached": false,
	})
	if h.facts[0].Resource.Environment != "prod" || h.facts[0].Source != "aws:autoscaling:DescribeAutoScalingGroups" {
		t.Errorf("env/source wrong: %+v", h.facts[0])
	}
}

func TestASGDeniedAndError(t *testing.T) {
	h := newHarness(config.Default())
	if err := collectASG(context.Background(), &fakeASG{err: accessDenied("AccessDenied")}, h.e); err != nil || len(h.gaps()) != 1 {
		t.Errorf("denied: %v %v", err, h.gaps())
	}
	boom := errors.New("boom")
	if err := collectASG(context.Background(), &fakeASG{err: boom}, h.e); !errors.Is(err, boom) {
		t.Errorf("want boom, got %v", err)
	}
}

type fakeInstances struct {
	pages [][]ec2types.Reservation
	err   error
}

func (f *fakeInstances) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	i := page(in.NextToken)
	return &ec2.DescribeInstancesOutput{Reservations: at(f.pages, i), NextToken: next(i, len(f.pages))}, f.err
}

func TestInstanceAvailabilityZones(t *testing.T) {
	api := &fakeInstances{pages: [][]ec2types.Reservation{
		{{Instances: []ec2types.Instance{{
			InstanceId: awssdk.String("i-1"), Placement: &ec2types.Placement{AvailabilityZone: awssdk.String("eu-west-1a")},
			Tags: []ec2types.Tag{{Key: awssdk.String("env"), Value: awssdk.String("dev")}},
		}}}},
		{{Instances: []ec2types.Instance{{InstanceId: awssdk.String("i-2"), Placement: &ec2types.Placement{AvailabilityZone: awssdk.String("eu-west-1b")}}, {InstanceId: awssdk.String("i-3")}}}},
	}}
	h := newHarness(config.Default())
	if err := collectInstances(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	p := "ec2.instance|arn:aws:ec2:eu-west-1:111111111111:instance/"
	h.assertFacts(t, map[string]any{
		p + "i-1|availability_zone": "eu-west-1a", p + "i-2|availability_zone": "eu-west-1b", p + "i-3|availability_zone": "",
	})
	if h.facts[0].Resource.Environment != "dev" {
		t.Errorf("env tag: %+v", h.facts[0].Resource)
	}
}

func TestInstancesDeniedAndError(t *testing.T) {
	h := newHarness(config.Default())
	if err := collectInstances(context.Background(), &fakeInstances{err: accessDenied("UnauthorizedOperation")}, h.e); err != nil || len(h.gaps()) != 1 {
		t.Errorf("denied: %v %v", err, h.gaps())
	}
	boom := errors.New("boom")
	if err := collectInstances(context.Background(), &fakeInstances{err: boom}, h.e); !errors.Is(err, boom) {
		t.Errorf("want boom, got %v", err)
	}
}
