package aws

import (
	"fmt"
	"strings"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var route53NoHealthCheckMeta = contracts.CheckMeta{
	ID:              "aws.route53.no_health_check",
	Title:           "Route 53 failover or weighted record has no health check",
	Provider:        "aws",
	ResourceKinds:   []string{"route53.record"},
	DefaultSeverity: contracts.SeverityMedium,
	Tags:            []string{"availability", "network"},
	Docs:            "Records that share a name and differ by a set identifier (failover, weighted, latency) only steer traffic away from a dead endpoint if each has a health check. Attach one.",
}

func init() { register(route53NoHealthCheckMeta, "", route53NoHealthCheck) }

// setIdentifier extracts the record's set identifier from its id
// (".../recordset/<name>/<type>/<identifier>"). Only non-simple routing
// policies (failover, weighted, latency, geo) have one: the scout emits no
// routing-policy fact, so this is how they are recognised.
func setIdentifier(id string) string {
	_, rest, found := strings.Cut(id, "/recordset/")
	if !found {
		return ""
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 3 {
		return ""
	}
	return parts[2]
}

func route53NoHealthCheck(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	identifier := setIdentifier(res.ID)
	if identifier == "" {
		return hit{}, false
	}
	f, attached, ok := boolOf(ix, res, "health_check.attached")
	if !ok || attached {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("Record set %q of %s has no health check.", identifier, res.ID),
		blast:    "DNS keeps answering with this endpoint when it is down, so a share of users reach a dead target.",
		remediation: fmt.Sprintf("Attach a health check:\n\nresource \"aws_route53_record\" \"main\" {\n  set_identifier  = %q\n  health_check_id = aws_route53_health_check.main.id\n}",
			identifier),
	}, true
}
