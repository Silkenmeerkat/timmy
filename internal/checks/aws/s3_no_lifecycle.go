package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var s3NoLifecycleMeta = contracts.CheckMeta{
	ID:              "aws.s3.no_lifecycle",
	Title:           "S3 bucket has no lifecycle rules",
	Provider:        "aws",
	ResourceKinds:   []string{"s3.bucket"},
	DefaultSeverity: contracts.SeverityLow,
	Tags:            []string{"capacity", "config"},
	Docs:            "Without lifecycle rules old versions and incomplete uploads accumulate forever. Add rules that expire noncurrent versions and abort stale multipart uploads.",
}

func init() { register(s3NoLifecycleMeta, "", s3NoLifecycle) }

func s3NoLifecycle(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, n, ok := intOf(ix, res, "lifecycle.rules_count")
	if !ok || n != 0 {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("Bucket %s has no lifecycle rules.", shortName(res.ID)),
		blast:    "Storage and cost grow without bound as old versions and failed uploads pile up.",
		remediation: fmt.Sprintf("Add a lifecycle rule:\n\nresource \"aws_s3_bucket_lifecycle_configuration\" \"main\" {\n  bucket = %q\n  rule {\n    id     = \"expire-noncurrent\"\n    status = \"Enabled\"\n    noncurrent_version_expiration {\n      noncurrent_days = 90\n    }\n    abort_incomplete_multipart_upload {\n      days_after_initiation = 7\n    }\n  }\n}",
			shortName(res.ID)),
	}, true
}
