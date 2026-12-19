package aws

import (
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
