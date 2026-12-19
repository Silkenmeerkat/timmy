package aws

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestACMExpiring(t *testing.T) {
	const k = "expires_in_days"
	runRows(t, "aws.acm.expiring", "acm.certificate", contracts.SeverityHigh, "", []row{
		{"29 days left", map[string]any{k: 29}, nil, "", []string{k}},
		{"30 days left", map[string]any{k: 30}, nil, "", nil},
		{"expired last week", map[string]any{k: -7}, nil, "", []string{k}},
		{"expires today", map[string]any{k: 0}, nil, "", []string{k}},
		{"no expiry date (pending certificate)", map[string]any{k: nil, "not_after": nil}, nil, "", nil},
		{"unknown", map[string]any{"status": "ISSUED"}, nil, "", nil},
	})
}

func TestACMExpiringDetailSaysHowLong(t *testing.T) {
	for days, want := range map[int]string{
		12: "expires in 12 days", 0: "expires in 0 days", -3: "expired 3 days ago",
	} {
		r := ref("acm.certificate", "arn:aws:acm:us-east-1:1:certificate/abc")
		got := run(t, "aws.acm.expiring", fact(t, r, "expires_in_days", days))
		if len(got) != 1 || !strings.Contains(got[0].Detail, want) {
			t.Errorf("days %d: %+v, want detail containing %q", days, got, want)
		}
	}
}
