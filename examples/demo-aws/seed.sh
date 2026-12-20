#!/bin/sh
# Seeds moto with a neglected AWS account. Runs inside the amazon/aws-cli
# container started by docker-compose.yml. AWS_ENDPOINT_URL points at moto,
# so every command below hits the emulator and never real AWS.
set -eu

case "${AWS_ENDPOINT_URL:-}" in
  http://moto:*|http://127.0.0.1:*|http://localhost:*) ;;
  *) echo "refusing to seed: AWS_ENDPOINT_URL must point at moto, got '${AWS_ENDPOINT_URL:-}'" >&2; exit 1 ;;
esac

# Wait for moto to answer.
i=0
until aws s3api list-buckets >/dev/null 2>&1; do
  i=$((i + 1))
  [ "$i" -le 30 ] || { echo "moto did not start" >&2; exit 1; }
  sleep 1
done

# S3: no versioning, no public access block, no lifecycle rules.
aws s3api create-bucket --bucket demo-assets

# RDS: one Availability Zone, no backups, no deletion protection.
aws rds create-db-instance \
  --db-instance-identifier demo-db \
  --db-instance-class db.t3.micro \
  --engine postgres \
  --master-username demo \
  --master-user-password demo-not-a-secret \
  --allocated-storage 20 \
  --backup-retention-period 0 \
  --no-multi-az \
  --no-deletion-protection >/dev/null

# Auto Scaling: one instance, one Availability Zone.
aws autoscaling create-launch-configuration \
  --launch-configuration-name demo-lc \
  --image-id ami-12c6146b \
  --instance-type t3.micro
aws autoscaling create-auto-scaling-group \
  --auto-scaling-group-name demo-asg \
  --launch-configuration-name demo-lc \
  --min-size 1 --max-size 1 --desired-capacity 1 \
  --availability-zones us-east-1a

# EBS: a volume with no snapshot.
aws ec2 create-volume --availability-zone us-east-1a --size 8 >/dev/null

echo "seeded: bucket demo-assets, RDS demo-db, ASG demo-asg, one EBS volume"
