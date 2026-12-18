package aws

import (
	"context"
	"slices"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// networkAPI is the read-only slice of the EC2 API used for VPC topology.
type networkAPI interface {
	DescribeVpcs(ctx context.Context, in *ec2.DescribeVpcsInput, opts ...func(*ec2.Options)) (*ec2.DescribeVpcsOutput, error)
	DescribeSubnets(ctx context.Context, in *ec2.DescribeSubnetsInput, opts ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error)
	DescribeNatGateways(ctx context.Context, in *ec2.DescribeNatGatewaysInput, opts ...func(*ec2.Options)) (*ec2.DescribeNatGatewaysOutput, error)
}

func tagMapEC2(ts []types.Tag) map[string]string {
	m := map[string]string{}
	for _, t := range ts {
		m[awssdk.ToString(t.Key)] = awssdk.ToString(t.Value)
	}
	return m
}

// collectNetwork needs all three listings to say anything true about NAT and
// AZ spread, so a denied call drops the whole network view (after auditing).
func collectNetwork(ctx context.Context, api networkAPI, e *emitter) error {
	vpcs := map[string]map[string]string{}
	vp := ec2.NewDescribeVpcsPaginator(api, &ec2.DescribeVpcsInput{})
	for vp.HasMorePages() {
		out, err := vp.NextPage(ctx)
		if err != nil {
			return e.fail("ec2", "DescribeVpcs", err)
		}
		for _, v := range out.Vpcs {
			vpcs[awssdk.ToString(v.VpcId)] = tagMapEC2(v.Tags)
		}
	}

	subnetAZ := map[string]string{}
	vpcSubnetAZs := map[string][]string{}
	sp := ec2.NewDescribeSubnetsPaginator(api, &ec2.DescribeSubnetsInput{})
	for sp.HasMorePages() {
		out, err := sp.NextPage(ctx)
		if err != nil {
			return e.fail("ec2", "DescribeSubnets", err)
		}
		for _, s := range out.Subnets {
			az, vpc := awssdk.ToString(s.AvailabilityZone), awssdk.ToString(s.VpcId)
			subnetAZ[awssdk.ToString(s.SubnetId)] = az
			vpcSubnetAZs[vpc] = append(vpcSubnetAZs[vpc], az)
		}
	}

	natCount := map[string]int{}
	natAZs := map[string][]string{}
	np := ec2.NewDescribeNatGatewaysPaginator(api, &ec2.DescribeNatGatewaysInput{})
	for np.HasMorePages() {
		out, err := np.NextPage(ctx)
		if err != nil {
			return e.fail("ec2", "DescribeNatGateways", err)
		}
		for _, n := range out.NatGateways {
			vpc, az := awssdk.ToString(n.VpcId), subnetAZ[awssdk.ToString(n.SubnetId)]
			r := e.ref("ec2.nat_gateway", e.arn("natgateway", awssdk.ToString(n.NatGatewayId)), tagMapEC2(n.Tags))
			const src = "aws:ec2:DescribeNatGateways"
			e.fact(r, "vpc_id", vpc, src)
			e.fact(r, "subnet_id", awssdk.ToString(n.SubnetId), src)
			e.fact(r, "availability_zone", az, src)
			e.fact(r, "state", string(n.State), src)
			e.fact(r, "connectivity_type", string(n.ConnectivityType), src)
			if n.State == types.NatGatewayStateAvailable {
				natCount[vpc]++
				if az != "" {
					natAZs[vpc] = append(natAZs[vpc], az)
				}
			}
		}
	}

	for _, id := range sortedKeys(vpcs) {
		r := e.ref("network.vpc", e.arn("vpc", id), vpcs[id])
		e.fact(r, "nat_gateway.count", natCount[id], "aws:ec2:DescribeNatGateways")
		e.fact(r, "nat_gateway.azs", distinctSorted(natAZs[id]), "aws:ec2:DescribeNatGateways")
		e.fact(r, "subnet.azs", distinctSorted(vpcSubnetAZs[id]), "aws:ec2:DescribeSubnets")
	}
	return nil
}

// distinctSorted returns the sorted unique values of s (never nil, so it
// serialises as [] rather than null).
func distinctSorted(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return append([]string{}, slices.Compact(out)...)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
