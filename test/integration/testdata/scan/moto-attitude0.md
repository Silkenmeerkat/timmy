# Timmy report card: grade F (0/100)

Scan `2`, generated 2026-12-14T10:00:00Z, level 0, attitude 0, 37 facts.

## Top stories

1. **Model says: RDS runs in a single Availability Zone**: The model's account of aws.rds.single\_az.
2. **Model says: RDS has no deletion protection**: The model's account of aws.rds.no\_deletion\_protection.
3. **Model says: RDS backups kept too briefly**: The model's account of aws.rds.backup\_retention.
4. **Model says: S3 bucket versioning is not enabled**: The model's account of aws.s3.versioning\_off.
5. **Model says: S3 bucket has no lifecycle rules**: The model's account of aws.s3.no\_lifecycle.

## Findings by severity

### Critical (3)

- **Root account has no MFA**: `arn:aws:iam::123456789012:root` (`aws.iam.root_no_mfa`)
  - Detail: The root user of account 123456789012 has no MFA device.
  - Blast radius: A stolen or guessed root password alone gives an attacker the whole account.
  - Fix: Enroll an MFA device for the root user in the IAM console (Security credentials). Terraform cannot manage root MFA.
- **RDS has no point-in-time recovery**: `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.rds.pitr_disabled`)
  - Detail: Automated backups are turned off on orders (retention is 0 days), so point-in-time recovery is unavailable.
  - Blast radius: If the database is corrupted, deleted or overwritten, its data cannot be recovered.
  - Fix: Turn automated backups on: resource "aws\_db\_instance" "main" { identifier = "orders" backup\_retention\_period = 7 }
- **S3 bucket may be publicly accessible**: `arn:aws:s3:::neglected-bucket` (`aws.s3.public`)
  - Detail: Bucket neglected-bucket does not enforce Block Public Access setting(s): block\_public\_acls, block\_public\_policy, ignore\_public\_acls, restrict\_public\_buckets.
  - Blast radius: Objects in this bucket can be made readable by anyone on the internet through an ACL or bucket policy.
  - Fix: Block all public access: resource "aws\_s3\_bucket\_public\_access\_block" "main" { bucket = "neglected-bucket" block\_public\_acls = true block\_public\_policy = true ignore\_public\_acls = true restrict\_public\_buckets = true }

### High (6)

- **Resource has no CloudWatch alarm**: `arn:aws:rds:us-east-1:123456789012:db:ledger` (`aws.cloudwatch.no_alarm`)
  - Detail: No CloudWatch alarm watches ledger (DBInstanceIdentifier=ledger).
  - Blast radius: Failures and saturation of this resource go unnoticed until users report them.
  - Fix: Add an alarm on the resource, for example: resource "aws\_cloudwatch\_metric\_alarm" "main" { alarm\_name = "ledger-alarm" namespace = "AWS/RDS" metric\_name = "CPUUtilization" dimensions = { DBInstanceIdentifier = "ledger" } comparison\_operator = "GreaterThanThreshold" threshold = 80 evaluation\_periods = 3 period = 300 statistic = "Average" }
- **Resource has no CloudWatch alarm**: `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.cloudwatch.no_alarm`)
  - Detail: No CloudWatch alarm watches orders (DBInstanceIdentifier=orders).
  - Blast radius: Failures and saturation of this resource go unnoticed until users report them.
  - Fix: Add an alarm on the resource, for example: resource "aws\_cloudwatch\_metric\_alarm" "main" { alarm\_name = "orders-alarm" namespace = "AWS/RDS" metric\_name = "CPUUtilization" dimensions = { DBInstanceIdentifier = "orders" } comparison\_operator = "GreaterThanThreshold" threshold = 80 evaluation\_periods = 3 period = 300 statistic = "Average" }
- **RDS backups kept too briefly**: `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.rds.backup_retention`)
  - Detail: Automated backups of orders are kept for 0 days; the minimum is 7.
  - Blast radius: Data damaged or deleted more than a few days ago cannot be restored from backup.
  - Fix: Raise the backup retention period to at least 7 days: resource "aws\_db\_instance" "main" { \# ... backup\_retention\_period = 7 }
- **RDS has no deletion protection**: `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.rds.no_deletion_protection`)
  - Detail: Deletion protection is off on orders.
  - Blast radius: One mistaken delete, from the console, a script or a Terraform destroy, removes the database.
  - Fix: Enable deletion protection: resource "aws\_db\_instance" "main" { identifier = "orders" deletion\_protection = true }
- **RDS runs in a single Availability Zone**: `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.rds.single_az`)
  - Detail: orders has no Multi-AZ standby.
  - Blast radius: An Availability Zone failure takes this database, and everything that depends on it, offline.
  - Fix: Enable Multi-AZ: resource "aws\_db\_instance" "main" { identifier = "orders" multi\_az = true }
- **S3 bucket versioning is not enabled**: `arn:aws:s3:::neglected-bucket` (`aws.s3.versioning_off`)
  - Detail: Versioning on bucket neglected-bucket is Disabled.
  - Blast radius: An accidental overwrite or delete of an object cannot be undone.
  - Fix: Enable versioning: resource "aws\_s3\_bucket\_versioning" "main" { bucket = "neglected-bucket" versioning\_configuration { status = "Enabled" } }

### Medium (2)

- **RDS restore not tested in 90 days**: `arn:aws:rds:us-east-1:123456789012:db:ledger` (`aws.rds.restore_untested`)
  - Detail: ledger has no timmy:last-restore-test tag, so there is no evidence of a restore test (limit: 90 days).
  - Blast radius: If the backups cannot be restored, this is only discovered during the outage that needs them.
  - Fix: Restore the latest snapshot into a scratch instance, verify it, delete it, then record the date: resource "aws\_db\_instance" "main" { \# ... tags = { "timmy:last-restore-test" = "YYYY-MM-DD" } }
- **RDS restore not tested in 90 days**: `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.rds.restore_untested`)
  - Detail: orders has no timmy:last-restore-test tag, so there is no evidence of a restore test (limit: 90 days).
  - Blast radius: If the backups cannot be restored, this is only discovered during the outage that needs them.
  - Fix: Restore the latest snapshot into a scratch instance, verify it, delete it, then record the date: resource "aws\_db\_instance" "main" { \# ... tags = { "timmy:last-restore-test" = "YYYY-MM-DD" } }

### Low (1)

- **S3 bucket has no lifecycle rules**: `arn:aws:s3:::neglected-bucket` (`aws.s3.no_lifecycle`)
  - Detail: Bucket neglected-bucket has no lifecycle rules.
  - Blast radius: Storage and cost grow without bound as old versions and failed uploads pile up.
  - Fix: Add a lifecycle rule: resource "aws\_s3\_bucket\_lifecycle\_configuration" "main" { bucket = "neglected-bucket" rule { id = "expire-noncurrent" status = "Enabled" noncurrent\_version\_expiration { noncurrent\_days = 90 } abort\_incomplete\_multipart\_upload { days\_after\_initiation = 7 } } }

## Grudges

- `arn:aws:rds:us-east-1:123456789012:db:ledger` (`aws.rds.restore_untested`): seen 2 times since 2026-12-14
- `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.cloudwatch.no_alarm`): seen 2 times since 2026-12-14
- `arn:aws:s3:::neglected-bucket` (`aws.s3.public`): seen 2 times since 2026-12-14
- `arn:aws:rds:us-east-1:123456789012:db:ledger` (`aws.cloudwatch.no_alarm`): seen 2 times since 2026-12-14
- `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.rds.pitr_disabled`): seen 2 times since 2026-12-14
- `arn:aws:iam::123456789012:root` (`aws.iam.root_no_mfa`): seen 2 times since 2026-12-14
- `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.rds.restore_untested`): seen 2 times since 2026-12-14
- `arn:aws:s3:::neglected-bucket` (`aws.s3.no_lifecycle`): seen 2 times since 2026-12-14
- `arn:aws:s3:::neglected-bucket` (`aws.s3.versioning_off`): seen 2 times since 2026-12-14
- `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.rds.backup_retention`): seen 2 times since 2026-12-14
- `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.rds.no_deletion_protection`): seen 2 times since 2026-12-14
- `arn:aws:rds:us-east-1:123456789012:db:orders` (`aws.rds.single_az`): seen 2 times since 2026-12-14
