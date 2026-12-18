# Terraform remediations

## Contents

- Rules
- Preferred patterns

## Rules

- Declare at least one `resource "type" "name"` or `module "name"` block.
- Use arguments of the existing resource where possible; show only the arguments that change plus the identifying ones (`identifier`, `bucket`).
- Name resources after the real resource in snake case.
- Never set arguments that delete or skip protection (see the MUST rules in SKILL.md).

## Preferred patterns

| Finding | Change |
|---|---|
| RDS backups disabled | `backup_retention_period = 7` (or more) |
| RDS single AZ | `multi_az = true` |
| RDS publicly accessible | `publicly_accessible = false` |
| RDS unencrypted | encryption cannot be switched on in place: use format `text` and describe snapshot, encrypted copy and restore |
| S3 public | `aws_s3_bucket_public_access_block` with all four settings `true` |
| S3 no versioning | `aws_s3_bucket_versioning` with `status = "Enabled"` |
| Security group open to world | replace `0.0.0.0/0` with the application CIDR in `cidr_blocks` |
| IAM wildcard | narrow `actions` and `resources` to what the Facts show is used |
