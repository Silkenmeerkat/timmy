package k8s

import (
	"fmt"
	"time"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// certWarnWindow is how far ahead an expiry counts as "expiring": cert-manager
// renews at two thirds of a 90-day lifetime by default, so a certificate still
// in the last 30 days has missed its renewal.
const certWarnWindow = 30 * 24 * time.Hour

var certExpiringMeta = contracts.CheckMeta{
	ID:              "k8s.cert.expiring",
	Title:           "Certificate expires within 30 days",
	Provider:        providerK8s,
	ResourceKinds:   []string{kindCertificate},
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"certificates", "availability"},
	Docs:            "An expired certificate breaks TLS for every client. A cert-manager Certificate within 30 days of expiry should already have been renewed: check the Issuer and the Certificate status.",
}

func init() { check.Register(NewCertExpiring(contracts.SystemClock{})) }

// certExpiring is the check bound to a clock. It is check.ClockAware, so
// `timmy scan` rebinds the registered instance to the scan clock.
type certExpiring struct{ clock contracts.Clock }

// NewCertExpiring builds the check against an injected clock; the registered
// instance uses the system clock until a scan binds it with check.BindClock.
func NewCertExpiring(clock contracts.Clock) check.Check { return certExpiring{clock: clock} }

func (certExpiring) Meta() contracts.CheckMeta { return certExpiringMeta }

// WithClock implements check.ClockAware.
func (certExpiring) WithClock(clock contracts.Clock) check.Check { return certExpiring{clock: clock} }

// Run implements check.Check.
func (c certExpiring) Run(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	now := c.clock.Now()
	var out findings
	for _, res := range ix.ByKind(kindCertificate) {
		fact, ok := ix.Value(res, "certificate.not_after")
		if !ok {
			continue
		}
		raw, ok := fact.Str()
		if !ok {
			continue
		}
		notAfter, err := time.Parse(time.RFC3339, raw)
		if err != nil || !notAfter.Before(now.Add(certWarnWindow)) {
			continue
		}
		when := notAfter.UTC().Format(time.RFC3339)
		detail := fmt.Sprintf("Certificate %s expires on %s, in %d days.", res.ID, when, int(notAfter.Sub(now).Hours()/24))
		if notAfter.Before(now) {
			detail = fmt.Sprintf("Certificate %s expired on %s.", res.ID, when)
		}
		ns, name := splitID(res.ID)
		out.add(certExpiringMeta, res, []string{fact.ID}, detail,
			fmt.Sprintf("Clients of the hosts served by %s get TLS errors once it expires.", res.ID),
			fmt.Sprintf("Find out why cert-manager has not renewed it: kubectl describe certificate %s -n %s, then check its Issuer. Renew by hand with cmctl renew %s -n %s. To renew earlier next time:\n\nspec:\n  duration: 2160h\n  renewBefore: 720h", name, ns, name, ns),
			"")
	}
	return out.list, out.err
}
