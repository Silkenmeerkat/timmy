package aws

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var s3VersioningOffMeta = contracts.CheckMeta{
	ID:              "aws.s3.versioning_off",
	Title:           "S3 bucket versioning is not enabled",
	Provider:        "aws",
	ResourceKinds:   []string{"s3.bucket"},
	DefaultSeverity: contracts.SeverityHigh,
	Tags:            []string{"data", "backup"},
	Docs:            "Without versioning an overwritten or deleted object is gone for good. Enable versioning and expire old versions with a lifecycle rule.",
}

func init() { register(s3VersioningOffMeta, "", s3VersioningOff) }

func s3VersioningOff(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	f, status, ok := strOf(ix, res, "versioning.status")
	if !ok || status == "Enabled" {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("Versioning on bucket %s is %s.", shortName(res.ID), status),
		blast:    "An accidental overwrite or delete of an object cannot be undone.",
		remediation: fmt.Sprintf("Enable versioning:\n\nresource \"aws_s3_bucket_versioning\" \"main\" {\n  bucket = %q\n  versioning_configuration {\n    status = \"Enabled\"\n  }\n}",
			shortName(res.ID)),
	}, true
}
