package aws

import (
	"slices"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var pabKeys = []string{
	"public_access_block.block_public_acls", "public_access_block.block_public_policy",
	"public_access_block.ignore_public_acls", "public_access_block.restrict_public_buckets",
}

func pab(a, b, c, d bool) map[string]any {
	return map[string]any{pabKeys[0]: a, pabKeys[1]: b, pabKeys[2]: c, pabKeys[3]: d}
}

func TestS3Public(t *testing.T) {
	runRows(t, "aws.s3.public", "s3.bucket", contracts.SeverityCritical, "", []row{
		{"nothing blocked", pab(false, false, false, false), nil, "", pabKeys},
		{"one flag open (acls)", pab(false, true, true, true), nil, "", pabKeys[:1]},
		{"one flag open (policy)", pab(true, false, true, true), nil, "", pabKeys[1:2]},
		{"one flag open (ignore)", pab(true, true, false, true), nil, "", pabKeys[2:3]},
		{"one flag open (restrict)", pab(true, true, true, false), nil, "", pabKeys[3:]},
		{"two flags open", pab(true, false, true, false), nil, "", []string{pabKeys[1], pabKeys[3]}},
		{"fully blocked", pab(true, true, true, true), nil, "", nil},
		{"no facts is unknown", map[string]any{"versioning.status": "Enabled"}, nil, "", nil},
		{"partly unknown: only known open flags count", map[string]any{pabKeys[0]: false}, nil, "", pabKeys[:1]},
		{"partly unknown but known flags blocked", map[string]any{pabKeys[0]: true}, nil, "", nil},
		{"wrong type is unknown", map[string]any{pabKeys[0]: "false"}, nil, "", nil},
	})
}

func TestS3PublicAccountBlockCoversBuckets(t *testing.T) {
	bucket := ref("s3.bucket", "arn:aws:s3:::open")
	other := ref("s3.bucket", "arn:aws:s3:::other-account")
	other.Account = "999999999999"
	acct := ref("s3.account", testAccount)
	var fs []contracts.Fact
	fs = append(fs, facts(t, bucket, pab(false, false, false, false))...)
	fs = append(fs, facts(t, other, pab(false, false, false, false))...)
	// The account blocks ACLs and policies, not the other two.
	fs = append(fs, facts(t, acct, pab(true, true, false, false))...)
	got := run(t, "aws.s3.public", fs...)
	if !slices.Equal(resourceIDs(got), []string{"arn:aws:s3:::open", "arn:aws:s3:::other-account"}) {
		t.Fatalf("findings = %v", resourceIDs(got))
	}
	for _, f := range got {
		var want []string
		if f.Resource.ID == bucket.ID {
			// acls/policy are covered by the account block; ignore/restrict are not,
			// and the account facts relied on are cited after the bucket's own.
			want = []string{
				contracts.FactID(bucket.ID, pabKeys[2]), contracts.FactID(acct.ID, pabKeys[2]),
				contracts.FactID(bucket.ID, pabKeys[3]), contracts.FactID(acct.ID, pabKeys[3]),
			}
		} else {
			for _, k := range pabKeys {
				want = append(want, contracts.FactID(f.Resource.ID, k))
			}
		}
		if !slices.Equal(f.Evidence, want) {
			t.Errorf("%s evidence = %v, want %v", f.Resource.ID, f.Evidence, want)
		}
	}
}

func TestS3PublicAccountBlockClosesAllGaps(t *testing.T) {
	bucket := ref("s3.bucket", "arn:aws:s3:::covered")
	acct := ref("s3.account", testAccount)
	fs := append(facts(t, bucket, pab(false, false, false, false)), facts(t, acct, pab(true, true, true, true))...)
	if got := run(t, "aws.s3.public", fs...); len(got) != 0 {
		t.Fatalf("account-level block should cover the bucket: %+v", got)
	}
}
