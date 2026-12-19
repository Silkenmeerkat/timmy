package aws

import (
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var iamRootKeysMeta = contracts.CheckMeta{
	ID:              "aws.iam.root_keys",
	Title:           "Root account has access keys",
	Provider:        "aws",
	ResourceKinds:   []string{"iam.account"},
	DefaultSeverity: contracts.SeverityCritical,
	Tags:            []string{"security", "iam"},
	Serious:         true,
	Docs:            "Root access keys give unrestricted, unauditable control of the account and cannot be limited by IAM policy. Delete them and use IAM roles.",
}

func init() { register(iamRootKeysMeta, "", iamRootKeys) }

func iamRootKeys(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, present, ok := boolOf(ix, res, "root.access_keys_present")
	if !ok || !present {
		return hit{}, false
	}
	return hit{
		evidence:    []string{f.ID},
		detail:      "The root user of account " + res.Account + " has active access keys.",
		blast:       "Anyone holding a root key controls the whole account, including billing, data and every IAM user.",
		remediation: "Delete the root access keys in the IAM console (Security credentials of the root user) and use IAM roles with least-privilege policies instead. Terraform cannot manage root keys.",
	}, true
}
