package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestRoute53NoHealthCheck(t *testing.T) {
	const k = "health_check.attached"
	zone := "arn:aws:route53:::hostedzone/Z1/recordset/www.example.com./A"
	cases := []struct {
		name string
		id   string
		kv   map[string]any
		want bool
	}{
		{"weighted record without a health check", zone + "/blue", map[string]any{k: false}, true},
		{"weighted record with a health check", zone + "/blue", map[string]any{k: true}, false},
		{"simple record without a health check", zone, map[string]any{k: false}, false},
		{"set identifier is empty", zone + "/", map[string]any{k: false}, false},
		{"health check unknown", zone + "/blue", map[string]any{"type": "A"}, false},
		{"health check of the wrong type", zone + "/blue", map[string]any{k: "no"}, false},
		{"id without a recordset part", "arn:aws:route53:::hostedzone/Z1", map[string]any{k: false}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := ref("route53.record", c.id)
			got := run(t, "aws.route53.no_health_check", facts(t, r, c.kv)...)
			if !c.want {
				if len(got) != 0 {
					t.Fatalf("want none, got %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Severity != contracts.SeverityMedium || got[0].Evidence[0] != contracts.FactID(c.id, k) || len(got[0].Evidence) != 1 {
				t.Fatalf("got %+v", got)
			}
			if got[0].Detail == "" || got[0].BlastRadius == "" || got[0].Remediation == "" {
				t.Errorf("prose missing: %+v", got[0])
			}
		})
	}
}
