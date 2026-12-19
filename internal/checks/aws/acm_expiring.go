package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// certWarnDays is how close to expiry a certificate gets flagged.
const certWarnDays = 30

var acmExpiringMeta = contracts.CheckMeta{
	ID:              "aws.acm.expiring",
	Title:           "ACM certificate expires within 30 days",
	Provider:        "aws",
	ResourceKinds:   []string{"acm.certificate"},
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"certificates", "availability"},
	Docs:            "An expired certificate makes every TLS client refuse the service. ACM renews DNS-validated certificates automatically; imported ones, and ones whose validation record was removed, must be renewed by hand.",
}

func init() { register(acmExpiringMeta, "", acmExpiring) }

func acmExpiring(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, days, ok := intOf(ix, res, "expires_in_days")
	if !ok || days >= certWarnDays {
		return hit{}, false
	}
	when := fmt.Sprintf("expires in %d days", days)
	if days < 0 {
		when = fmt.Sprintf("expired %d days ago", -days)
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("Certificate %s %s.", shortName(res.ID), when),
		blast:    "Browsers and API clients reject TLS connections to every endpoint that serves this certificate.",
		remediation: fmt.Sprintf("Renew or re-issue it, and prefer DNS validation so ACM renews it by itself:\n\nresource \"aws_acm_certificate\" \"main\" {\n  domain_name       = \"example.com\"\n  validation_method = \"DNS\"\n}\n\n# certificate: %s",
			res.ID),
	}, true
}
