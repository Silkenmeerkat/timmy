package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestVPCSingleNAT(t *testing.T) {
	const n, az = "nat_gateway.count", "subnet.azs"
	two := []string{"us-east-1a", "us-east-1b"}
	runRows(t, "aws.vpc.single_nat", "network.vpc", contracts.SeverityMedium, "network.blackhole_az", []row{
		{"one NAT serving two zones", map[string]any{n: 1, az: two}, nil, "", []string{n, az}},
		{"one NAT serving three zones", map[string]any{n: 1, az: append([]string{"us-east-1c"}, two...)}, nil, "", []string{n, az}},
		{"one NAT, one zone", map[string]any{n: 1, az: []string{"us-east-1a"}}, nil, "", nil},
		{"two NATs, two zones", map[string]any{n: 2, az: two}, nil, "", nil},
		{"no NAT at all", map[string]any{n: 0, az: two}, nil, "", nil},
		{"count unknown", map[string]any{az: two}, nil, "", nil},
		{"zones unknown", map[string]any{n: 1}, nil, "", nil},
		{"wrong types", map[string]any{n: "1", az: "a,b"}, nil, "", nil},
	})
}
