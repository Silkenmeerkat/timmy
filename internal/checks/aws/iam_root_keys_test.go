package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestIAMRootKeys(t *testing.T) {
	const k = "root.access_keys_present"
	runRows(t, "aws.iam.root_keys", "iam.account", contracts.SeverityCritical, "", []row{
		{"root has keys", map[string]any{k: true}, nil, "", []string{k}},
		{"root has none", map[string]any{k: false}, nil, "", nil},
		{"unknown", map[string]any{"root.mfa_enabled": false}, nil, "", nil},
		{"wrong type", map[string]any{k: "true"}, nil, "", nil},
	})
}
