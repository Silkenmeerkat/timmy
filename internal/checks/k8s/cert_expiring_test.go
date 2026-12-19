package k8s

import (
	"testing"
	"time"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func certIndex(t *testing.T, notAfter any) *contracts.FactIndex {
	t.Helper()
	res := resource("cert-manager.io/v1/Certificate", "legacy/api-tls", nil)
	vals := map[string]any{"certificate.ready": true}
	if notAfter != missing {
		vals["certificate.not_after"] = notAfter
	}
	return index(factsFor(t, res, vals))
}

func TestCertExpiring(t *testing.T) {
	c := NewCertExpiring(contracts.FixedClock(testNow))
	at := func(d time.Duration) any { return testNow.Add(d).Format(time.RFC3339) }
	const day = 24 * time.Hour
	rows := []struct {
		name     string
		notAfter any
		want     bool
	}{
		{"expires tomorrow", at(day), true},
		{"one second short of 30 days", at(30*day - time.Second), true},
		{"exactly 30 days", at(30 * day), false},
		{"31 days", at(31 * day), false},
		{"already expired", at(-day), true},
		{"expires right now", at(0), true},
		{"unknown", missing, false},
		{"null", nil, false},
		{"unparseable", "soon", false},
		{"wrong type", 12, false},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			got := runCheck(t, c, certIndex(t, r.notAfter))
			if !r.want {
				if len(got) != 0 {
					t.Fatalf("want none, got %+v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("want 1 finding, got %d", len(got))
			}
			f := got[0]
			if f.CheckID != "k8s.cert.expiring" || f.Severity != contracts.SeverityHigh || f.ExperimentHint != "" || f.Resource.ID != "legacy/api-tls" {
				t.Errorf("header: %+v", f)
			}
			if want := factIDs(resource("cert-manager.io/v1/Certificate", "legacy/api-tls", nil), "certificate.not_after"); !equal(f.Evidence, want) {
				t.Errorf("evidence = %v, want %v", f.Evidence, want)
			}
		})
	}
}

func TestCertExpiringText(t *testing.T) {
	c := NewCertExpiring(contracts.FixedClock(testNow))
	cases := []struct{ notAfter, detail string }{
		{"2020-01-01T00:00:00Z", "Certificate legacy/api-tls expired on 2020-01-01T00:00:00Z."},
		{"2027-01-01T09:00:00Z", "Certificate legacy/api-tls expires on 2027-01-01T09:00:00Z, in 14 days."},
		{"2026-12-19T08:59:59Z", "Certificate legacy/api-tls expires on 2026-12-19T08:59:59Z, in 0 days."},
	}
	for _, tc := range cases {
		got := runCheck(t, c, certIndex(t, tc.notAfter))
		if len(got) != 1 || got[0].Detail != tc.detail {
			t.Errorf("got %+v, want detail %q", got, tc.detail)
		}
		if len(got) == 1 && (got[0].BlastRadius == "" || got[0].Remediation == "") {
			t.Errorf("blast/remediation empty: %+v", got[0])
		}
	}
}

func TestCertExpiringUsesNonUTCInstants(t *testing.T) {
	// 2027-01-10T12:00:00+05:00 is 07:00 UTC, 22 days away: still due.
	got := runCheck(t, NewCertExpiring(contracts.FixedClock(testNow)), certIndex(t, "2027-01-10T12:00:00+05:00"))
	if len(got) != 1 {
		t.Fatalf("got %d findings", len(got))
	}
}

func TestCertExpiringRegisteredWithRealClock(t *testing.T) {
	// The registered instance reads the system clock: a 2020 certificate is
	// expired whatever day the test runs.
	got := runCheck(t, mustCheck(t, "k8s.cert.expiring"), certIndex(t, "2020-01-01T00:00:00Z"))
	if len(got) != 1 {
		t.Fatalf("got %d findings", len(got))
	}
}

func TestRegisteredCertExpiringFollowsTheClockItIsBoundTo(t *testing.T) {
	registered, ok := check.Lookup("k8s.cert.expiring")
	if !ok {
		t.Fatal("k8s.cert.expiring is not registered")
	}
	aware, ok := registered.(check.ClockAware)
	if !ok {
		t.Fatal("the registered check must accept a clock")
	}
	ix := certIndex(t, testNow.Add(10*24*time.Hour).Format(time.RFC3339))

	soon := runCheck(t, aware.WithClock(contracts.FixedClock(testNow)), ix)
	if len(soon) != 1 {
		t.Fatalf("expiring in 10 days at testNow: want 1 finding, got %d", len(soon))
	}
	longBefore := runCheck(t, aware.WithClock(contracts.FixedClock(testNow.Add(-90*24*time.Hour))), ix)
	if len(longBefore) != 0 {
		t.Fatalf("90 days earlier the certificate is far from expiry: want none, got %d", len(longBefore))
	}
}
