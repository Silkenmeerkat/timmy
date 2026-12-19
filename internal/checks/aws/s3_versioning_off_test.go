package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestS3VersioningOff(t *testing.T) {
	const k = "versioning.status"
	runRows(t, "aws.s3.versioning_off", "s3.bucket", contracts.SeverityHigh, "", []row{
		{"disabled", map[string]any{k: "Disabled"}, nil, "", []string{k}},
		{"suspended", map[string]any{k: "Suspended"}, nil, "", []string{k}},
		{"enabled", map[string]any{k: "Enabled"}, nil, "", nil},
		{"unknown", map[string]any{"encryption.enabled": true}, nil, "", nil},
		{"null", map[string]any{k: nil}, nil, "", nil},
	})
}
