package aws

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestRoute53NoHealthCheck(t *testing.T) {
	const hc, rp = "health_check.attached", "routing_policy"
	runRows(t, "aws.route53.no_health_check", "route53.record", contracts.SeverityMedium, "", []row{
		{"failover record without a health check", map[string]any{hc: false, rp: "failover"}, nil, "", []string{hc, rp}},
		{"weighted record without a health check", map[string]any{hc: false, rp: "weighted"}, nil, "", []string{hc, rp}},
		{"failover record with a health check", map[string]any{hc: true, rp: "failover"}, nil, "", nil},
		{"weighted record with a health check", map[string]any{hc: true, rp: "weighted"}, nil, "", nil},
		{"simple record", map[string]any{hc: false, rp: "simple"}, nil, "", nil},
		{"latency record", map[string]any{hc: false, rp: "latency"}, nil, "", nil},
		{"geolocation record", map[string]any{hc: false, rp: "geolocation"}, nil, "", nil},
		{"multivalue record", map[string]any{hc: false, rp: "multivalue"}, nil, "", nil},
		{"routing policy unknown", map[string]any{hc: false}, nil, "", nil},
		{"routing policy null", map[string]any{hc: false, rp: nil}, nil, "", nil},
		{"routing policy of the wrong type", map[string]any{hc: false, rp: 3}, nil, "", nil},
		{"health check unknown", map[string]any{rp: "weighted"}, nil, "", nil},
		{"health check of the wrong type", map[string]any{hc: "no", rp: "weighted"}, nil, "", nil},
	})
}

func TestRoute53NoHealthCheckDoesNotNeedASetIdentifierInTheID(t *testing.T) {
	// The policy fact decides; the id's shape is not consulted.
	r := ref("route53.record", "arn:aws:route53:::hostedzone/Z1/recordset/www.example.com./A")
	got := run(t, "aws.route53.no_health_check", facts(t, r, map[string]any{"health_check.attached": false, "routing_policy": "failover"})...)
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	if strings.Contains(got[0].Remediation, "set_identifier") {
		t.Errorf("no set identifier is known, so none must be invented:\n%s", got[0].Remediation)
	}
	if !strings.Contains(got[0].Detail, "failover") {
		t.Errorf("detail should name the routing policy: %q", got[0].Detail)
	}
}

func TestRoute53NoHealthCheckRemediationUsesTheSetIdentifier(t *testing.T) {
	r := ref("route53.record", "arn:aws:route53:::hostedzone/Z1/recordset/www.example.com./A/blue")
	got := run(t, "aws.route53.no_health_check", facts(t, r, map[string]any{"health_check.attached": false, "routing_policy": "weighted"})...)
	if len(got) != 1 || !strings.Contains(got[0].Remediation, `set_identifier  = "blue"`) || !strings.Contains(got[0].Detail, "blue") {
		t.Fatalf("got %+v", got)
	}
}

func TestSetIdentifier(t *testing.T) {
	for id, want := range map[string]string{
		"arn:aws:route53:::hostedzone/Z1/recordset/www.example.com./A/blue": "blue",
		"arn:aws:route53:::hostedzone/Z1/recordset/www.example.com./A":      "",
		"arn:aws:route53:::hostedzone/Z1/recordset/www.example.com./A/":     "",
		"arn:aws:route53:::hostedzone/Z1":                                   "",
	} {
		if got := setIdentifier(id); got != want {
			t.Errorf("setIdentifier(%q) = %q, want %q", id, got, want)
		}
	}
}
