package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestS3NoLifecycle(t *testing.T) {
	const k = "lifecycle.rules_count"
	runRows(t, "aws.s3.no_lifecycle", "s3.bucket", contracts.SeverityLow, "", []row{
		{"no rules", map[string]any{k: 0}, nil, "", []string{k}},
		{"one rule", map[string]any{k: 1}, nil, "", nil},
		{"unknown", map[string]any{"encryption.enabled": true}, nil, "", nil},
		{"wrong type", map[string]any{k: "0"}, nil, "", nil},
	})
}
