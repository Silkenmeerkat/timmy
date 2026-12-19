# Timmy report card: grade D (60/100)

Scan `scan-0001`, generated 2026-12-18T09:30:00Z, level 0, attitude 2, 42 facts.

## Top stories

1. **No backups**: Backups are disabled.
   > Not joking: the database has no backups.
2. **Single-AZ database**: The main database lives in one zone.
   > One zone is not a plan.
3. **Unversioned logs**: Log bucket cannot be restored.
   > Nobody listens, but aws\_s3\_bucket.logs has versioning is Suspended. When it goes wrong, orders go down. Fix: enable it. You are welcome.

## Findings by severity

### Critical (1)

- **RDS has no backups**: `aws_db_instance.main` (`tf.rds.backup`)
  - Detail: backup retention is 0 days
  - Blast radius: orders go down
  - Fix: enable it

### High (1)

- **RDS is single-AZ**: `aws_db_instance.main` (`tf.rds.multi_az`)
  - Detail: multi\_az is false
  - Blast radius: orders go down
  - Fix: enable it

### Medium (1)

- **Bucket versioning off**: `aws_s3_bucket.logs` (`tf.s3.versioning`)
  - Detail: versioning is Suspended
  - Blast radius: orders go down
  - Fix: enable it

### Low (1)

- **Single NAT gateway**: `aws_nat_gateway.a` (`tf.nat.single_gateway`)
  - Detail: one gateway serves 3 AZs
  - Blast radius: orders go down
  - Fix: enable it

## Experiment drafts

Drafts are files only. Nothing has been run.

- `exp-1.json`: rds:failover on staging (aws\_fis), for finding `6ec519170186b949`
  - Hypothesis: Failover completes in 120s.

## Grudges

- `aws_nat_gateway.a` (`tf.nat.single_gateway`): seen 3 times since 2026-11-01
  > Again. aws\_nat\_gateway.a again. one gateway serves 3 AZs. It is so obvious. When traffic goes sideways, orders go down. Fix: enable it. I have now seen this 3 times.

## Check errors

- aws.iam.x: access denied
