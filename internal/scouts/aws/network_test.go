package aws

import (
	"context"
	"errors"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/Silkenmeerkat/timmy/internal/config"
)

type fakeNet struct {
	vpcs                    [][]types.Vpc
	subnets                 [][]types.Subnet
	nats                    [][]types.NatGateway
	errVpcs, errSub, errNat error
}

func (f *fakeNet) DescribeVpcs(_ context.Context, in *ec2.DescribeVpcsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcsOutput, error) {
	i := page(in.NextToken)
	return &ec2.DescribeVpcsOutput{Vpcs: at(f.vpcs, i), NextToken: next(i, len(f.vpcs))}, f.errVpcs
}

func (f *fakeNet) DescribeSubnets(_ context.Context, in *ec2.DescribeSubnetsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error) {
	i := page(in.NextToken)
	return &ec2.DescribeSubnetsOutput{Subnets: at(f.subnets, i), NextToken: next(i, len(f.subnets))}, f.errSub
}

func (f *fakeNet) DescribeNatGateways(_ context.Context, in *ec2.DescribeNatGatewaysInput, _ ...func(*ec2.Options)) (*ec2.DescribeNatGatewaysOutput, error) {
	i := page(in.NextToken)
	return &ec2.DescribeNatGatewaysOutput{NatGateways: at(f.nats, i), NextToken: next(i, len(f.nats))}, f.errNat
}

func subnet(id, vpc, az string) types.Subnet {
	return types.Subnet{SubnetId: awssdk.String(id), VpcId: awssdk.String(vpc), AvailabilityZone: awssdk.String(az)}
}

func nat(id, vpc, sub string, state types.NatGatewayState) types.NatGateway {
	return types.NatGateway{
		NatGatewayId: awssdk.String(id), VpcId: awssdk.String(vpc), SubnetId: awssdk.String(sub), State: state,
		ConnectivityType: types.ConnectivityTypePublic,
	}
}

const ec2p = "arn:aws:ec2:eu-west-1:111111111111:"

func TestNetworkFacts(t *testing.T) {
	api := &fakeNet{
		vpcs: [][]types.Vpc{{{VpcId: awssdk.String("vpc-good"), Tags: []types.Tag{{Key: awssdk.String("env"), Value: awssdk.String("prod")}}}}, {{VpcId: awssdk.String("vpc-bad")}, {VpcId: awssdk.String("vpc-empty")}}},
		subnets: [][]types.Subnet{
			{subnet("s1", "vpc-good", "eu-west-1b"), subnet("s2", "vpc-good", "eu-west-1a")},
			{subnet("s3", "vpc-good", "eu-west-1a"), subnet("s4", "vpc-bad", "eu-west-1a")},
		},
		nats: [][]types.NatGateway{
			{nat("nat-1", "vpc-good", "s1", types.NatGatewayStateAvailable)},
			{nat("nat-2", "vpc-good", "s2", types.NatGatewayStateAvailable), nat("nat-3", "vpc-bad", "s4", types.NatGatewayStateDeleted),
				nat("nat-4", "vpc-bad", "s-unknown", types.NatGatewayStateAvailable)},
		},
	}
	h := newHarness(config.Default())
	if err := collectNetwork(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	g, b, em := "network.vpc|"+ec2p+"vpc/vpc-good|", "network.vpc|"+ec2p+"vpc/vpc-bad|", "network.vpc|"+ec2p+"vpc/vpc-empty|"
	n := func(id string) string { return "ec2.nat_gateway|" + ec2p + "natgateway/" + id + "|" }
	h.assertFacts(t, map[string]any{
		g + "nat_gateway.count": float64(2), g + "nat_gateway.azs": []any{"eu-west-1a", "eu-west-1b"}, g + "subnet.azs": []any{"eu-west-1a", "eu-west-1b"},
		b + "nat_gateway.count": float64(1), b + "nat_gateway.azs": []any{}, b + "subnet.azs": []any{"eu-west-1a"},
		em + "nat_gateway.count": float64(0), em + "nat_gateway.azs": []any{}, em + "subnet.azs": []any{},
		n("nat-1") + "vpc_id": "vpc-good", n("nat-1") + "subnet_id": "s1", n("nat-1") + "availability_zone": "eu-west-1b",
		n("nat-1") + "state": "available", n("nat-1") + "connectivity_type": "public",
		n("nat-2") + "vpc_id": "vpc-good", n("nat-2") + "subnet_id": "s2", n("nat-2") + "availability_zone": "eu-west-1a",
		n("nat-2") + "state": "available", n("nat-2") + "connectivity_type": "public",
		n("nat-3") + "vpc_id": "vpc-bad", n("nat-3") + "subnet_id": "s4", n("nat-3") + "availability_zone": "eu-west-1a",
		n("nat-3") + "state": "deleted", n("nat-3") + "connectivity_type": "public",
		n("nat-4") + "vpc_id": "vpc-bad", n("nat-4") + "subnet_id": "s-unknown", n("nat-4") + "availability_zone": "",
		n("nat-4") + "state": "available", n("nat-4") + "connectivity_type": "public",
	})
}

func TestNetworkDeniedAndErrors(t *testing.T) {
	denied := accessDenied("UnauthorizedOperation")
	for name, api := range map[string]*fakeNet{"vpcs": {errVpcs: denied}, "subnets": {errSub: denied}, "nats": {errNat: denied}} {
		h := newHarness(config.Default())
		if err := collectNetwork(context.Background(), api, h.e); err != nil || len(h.facts) != 0 || len(h.gaps()) != 1 {
			t.Errorf("%s: err=%v facts=%d gaps=%v (a partial network view would claim wrong NAT/AZ spread)", name, err, len(h.facts), h.gaps())
		}
	}
	boom := errors.New("boom")
	for name, api := range map[string]*fakeNet{"vpcs": {errVpcs: boom}, "subnets": {errSub: boom}, "nats": {errNat: boom}} {
		if err := collectNetwork(context.Background(), api, newHarness(config.Default()).e); !errors.Is(err, boom) {
			t.Errorf("%s: want boom, got %v", name, err)
		}
	}
}

func TestNetworkEnvironmentFromTags(t *testing.T) {
	n := nat("nat-t", "vpc-good", "s1", types.NatGatewayStateAvailable)
	n.Tags = []types.Tag{{Key: awssdk.String("env"), Value: awssdk.String("stage")}}
	api := &fakeNet{
		vpcs: [][]types.Vpc{{{VpcId: awssdk.String("vpc-good"), Tags: []types.Tag{{Key: awssdk.String("env"), Value: awssdk.String("prod")}}}}},
		nats: [][]types.NatGateway{{n}},
	}
	h := newHarness(config.Default())
	if err := collectNetwork(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	envs := map[string]string{}
	for _, f := range h.facts {
		envs[f.Resource.Kind] = f.Resource.Environment
	}
	if envs["network.vpc"] != "prod" || envs["ec2.nat_gateway"] != "stage" {
		t.Errorf("environments from tags: %v", envs)
	}
}
