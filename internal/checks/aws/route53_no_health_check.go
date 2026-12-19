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
	Docs:            "Failover and weighted records only steer traffic away from a dead endpoint if each has a health check. Attach one. Latency, geolocation and simple records are not judged.",
}

func init() { register(route53NoHealthCheckMeta, "", route53NoHealthCheck) }

// setIdentifier extracts the record's set identifier from its id
// (".../recordset/<name>/<type>/<identifier>"); "" when it has none.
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
	pf, policy, ok := strOf(ix, res, "routing_policy")
	if !ok || (policy != "failover" && policy != "weighted") {
		return hit{}, false
	}
	f, attached, ok := boolOf(ix, res, "health_check.attached")
	if !ok || attached {
		return hit{}, false
	}
	identifier, setLine := setIdentifier(res.ID), ""
	label := res.ID
	if identifier != "" {
		setLine = fmt.Sprintf("  set_identifier  = %q\n", identifier)
		label = fmt.Sprintf("record set %q of %s", identifier, res.ID)
	}
	return hit{
		evidence: []string{f.ID, pf.ID},
		detail:   fmt.Sprintf("The %s record %s has no health check.", policy, label),
		blast:    "DNS keeps answering with this endpoint when it is down, so a share of users reach a dead target.",
		remediation: "Attach a health check:\n\nresource \"aws_route53_record\" \"main\" {\n" + setLine +
			"  health_check_id = aws_route53_health_check.main.id\n}",
	}, true
}
