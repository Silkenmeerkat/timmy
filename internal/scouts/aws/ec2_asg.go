package aws

import (
	"context"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
)

// asgAPI is the read-only slice of the Auto Scaling API the scout uses.
type asgAPI interface {
	DescribeAutoScalingGroups(ctx context.Context, in *autoscaling.DescribeAutoScalingGroupsInput, opts ...func(*autoscaling.Options)) (*autoscaling.DescribeAutoScalingGroupsOutput, error)
}

// instancesAPI lists EC2 instances.
type instancesAPI interface {
	DescribeInstances(ctx context.Context, in *ec2.DescribeInstancesInput, opts ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error)
}

func collectASG(ctx context.Context, api asgAPI, e *emitter) error {
	const src = "aws:autoscaling:DescribeAutoScalingGroups"
	p := autoscaling.NewDescribeAutoScalingGroupsPaginator(api, &autoscaling.DescribeAutoScalingGroupsInput{})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return e.fail("autoscaling", "DescribeAutoScalingGroups", err)
		}
		for _, g := range out.AutoScalingGroups {
			tags := map[string]string{}
			for _, t := range g.Tags {
				tags[awssdk.ToString(t.Key)] = awssdk.ToString(t.Value)
			}
			r := e.ref("ec2.autoscaling_group", awssdk.ToString(g.AutoScalingGroupARN), tags)
			e.fact(r, "min_size", awssdk.ToInt32(g.MinSize), src)
			e.fact(r, "max_size", awssdk.ToInt32(g.MaxSize), src)
			e.fact(r, "desired", awssdk.ToInt32(g.DesiredCapacity), src)
			e.fact(r, "azs", g.AvailabilityZones, src)
			e.fact(r, "health_check_type", awssdk.ToString(g.HealthCheckType), src)
			e.fact(r, "load_balancer.attached", len(g.TargetGroupARNs) > 0 || len(g.LoadBalancerNames) > 0, src)
			e.alarmCount(r, "AutoScalingGroupName", awssdk.ToString(g.AutoScalingGroupName), "")
		}
	}
	return nil
}

func collectInstances(ctx context.Context, api instancesAPI, e *emitter) error {
	p := ec2.NewDescribeInstancesPaginator(api, &ec2.DescribeInstancesInput{})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return e.fail("ec2", "DescribeInstances", err)
		}
		for _, res := range out.Reservations {
			for _, i := range res.Instances {
				tags := map[string]string{}
				for _, t := range i.Tags {
					tags[awssdk.ToString(t.Key)] = awssdk.ToString(t.Value)
				}
				r := e.ref("ec2.instance", e.arn("instance", awssdk.ToString(i.InstanceId)), tags)
				az := ""
				if i.Placement != nil {
					az = awssdk.ToString(i.Placement.AvailabilityZone)
				}
				e.fact(r, "availability_zone", az, "aws:ec2:DescribeInstances")
			}
		}
	}
	return nil
}
