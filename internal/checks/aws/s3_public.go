package aws

import (
	"fmt"
	"strings"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// publicAccessBlockKeys are the four S3 Block Public Access settings, on both
// buckets and accounts.
var publicAccessBlockKeys = []string{
	"public_access_block.block_public_acls",
	"public_access_block.block_public_policy",
	"public_access_block.ignore_public_acls",
	"public_access_block.restrict_public_buckets",
}

var s3PublicMeta = contracts.CheckMeta{
	ID:              "aws.s3.public",
	Title:           "S3 bucket may be publicly accessible",
	Provider:        "aws",
	ResourceKinds:   []string{"s3.bucket"},
	DefaultSeverity: contracts.SeverityCritical,
	Tags:            []string{"security", "data"},
	Serious:         true,
	Docs:            "Block Public Access has four settings; unless all four are on, an ACL or bucket policy can expose the bucket's objects to the internet. A setting enabled for the whole account also counts. Turn all four on.",
}

func init() { register(s3PublicMeta, "", s3Public) }

// s3Public flags a bucket when any of its four settings is off and the
// account-level setting of the same name does not cover it. Settings that are
// not known are ignored.
func s3Public(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	var evidence, open []string
	for _, key := range publicAccessBlockKeys {
		f, blocked, ok := boolOf(ix, res, key)
		if !ok || blocked {
			continue
		}
		af, account, known := accountBlock(ix, res.Account, key)
		if known && account {
			continue
		}
		evidence = append(evidence, f.ID)
		if known {
			evidence = append(evidence, af.ID)
		}
		open = append(open, strings.TrimPrefix(key, "public_access_block."))
	}
	if len(open) == 0 {
		return hit{}, false
	}
	return hit{
		evidence: evidence,
		detail:   fmt.Sprintf("Bucket %s does not enforce Block Public Access setting(s): %s.", shortName(res.ID), strings.Join(open, ", ")),
		blast:    "Objects in this bucket can be made readable by anyone on the internet through an ACL or bucket policy.",
		remediation: fmt.Sprintf("Block all public access:\n\nresource \"aws_s3_bucket_public_access_block\" \"main\" {\n  bucket                  = %q\n  block_public_acls       = true\n  block_public_policy     = true\n  ignore_public_acls      = true\n  restrict_public_buckets = true\n}",
			shortName(res.ID)),
	}, true
}

// accountBlock reads the account-wide setting key for account.
func accountBlock(ix *contracts.FactIndex, account, key string) (contracts.Fact, bool, bool) {
	for _, acct := range ix.ByKind("s3.account") {
		if acct.Account == account {
			return boolOf(ix, acct, key)
		}
	}
	return contracts.Fact{}, false, false
}
