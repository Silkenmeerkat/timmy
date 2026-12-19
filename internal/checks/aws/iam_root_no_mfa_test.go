package aws

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestIAMRootNoMFA(t *testing.T) {
	const k = "root.mfa_enabled"
	runRows(t, "aws.iam.root_no_mfa", "iam.account", contracts.SeverityCritical, "", []row{
		{"mfa off", map[string]any{k: false}, nil, "", []string{k}},
		{"mfa on", map[string]any{k: true}, nil, "", nil},
		{"unknown", map[string]any{"root.access_keys_present": true}, nil, "", nil},
		{"wrong type", map[string]any{k: "false"}, nil, "", nil},
	})
}
