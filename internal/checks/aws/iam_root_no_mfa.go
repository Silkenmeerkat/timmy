package aws

import (
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var iamRootNoMFAMeta = contracts.CheckMeta{
	ID:              "aws.iam.root_no_mfa",
	Title:           "Root account has no MFA",
	Provider:        "aws",
	ResourceKinds:   []string{"iam.account"},
	DefaultSeverity: contracts.SeverityCritical,
	Tags:            []string{"security", "iam"},
	Serious:         true,
	Docs:            "A root password without a second factor is one phish away from full account takeover. Enroll a hardware or virtual MFA device for the root user.",
}

func init() { register(iamRootNoMFAMeta, "", iamRootNoMFA) }

func iamRootNoMFA(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, on, ok := boolOf(ix, res, "root.mfa_enabled")
	if !ok || on {
		return hit{}, false
	}
	return hit{
		evidence:    []string{f.ID},
		detail:      "The root user of account " + res.Account + " has no MFA device.",
		blast:       "A stolen or guessed root password alone gives an attacker the whole account.",
		remediation: "Enroll an MFA device for the root user in the IAM console (Security credentials). Terraform cannot manage root MFA.",
	}, true
}
