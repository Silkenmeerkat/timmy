# Timmy report card: grade D (61/100)

Scan `scan-integration`, generated 2026-12-18T09:30:00Z, level 0, attitude 2, 46 facts.

## Top stories

1. **The main database has no backups**: Backup retention is zero, so nothing can be restored.
   > Not joking: the main database keeps no backups.
2. **One zone away from an outage**: The main database runs in a single availability zone.
   > Called it. aws\_db\_instance.main sits in one place: multi\_az is false. When it blinks, orders cannot be recovered or served. Fix: set it in the Terraform resource and re-apply.

## Findings by severity

### Critical (1)

- **RDS has no backups**: `aws_db_instance.main` (`tf.rds.backup`)
  - Detail: backup retention is 0 days
  - Blast radius: orders cannot be recovered or served
  - Fix: set it in the Terraform resource and re-apply

### High (1)

- **RDS is single-AZ**: `aws_db_instance.main` (`tf.rds.multi_az`)
  - Detail: multi\_az is false
  - Blast radius: orders cannot be recovered or served
  - Fix: set it in the Terraform resource and re-apply

### Medium (1)

- **Bucket versioning is not enabled**: `aws_s3_bucket.logs` (`tf.s3.versioning`)
  - Detail: versioning status is Suspended
  - Blast radius: orders cannot be recovered or served
  - Fix: set it in the Terraform resource and re-apply

## Grudges

- `aws_s3_bucket.logs` (`tf.s3.versioning`): seen 4 times since 2026-11-20
  > AGAIN. Nobody listens, but aws\_s3\_bucket.logs has versioning status is Suspended. When it goes wrong, orders cannot be recovered or served. Fix: set it in the Terraform resource and re-apply. You are welcome. I have now seen this 4 times. I am writing this down.
