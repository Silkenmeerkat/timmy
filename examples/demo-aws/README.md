# Demo: scan a fake AWS account (moto)

This demo scans an emulated AWS account. It never talks to real AWS.

- [moto](https://github.com/getmoto/moto) is an AWS emulator. It runs in a container and forgets everything when it stops.
- The credentials are dummies. moto accepts any value.
- `seed.sh` runs inside an `amazon/aws-cli` container. It refuses to run unless the endpoint is moto.

You need Docker with the compose plugin, and Go 1.26 or newer (or a `timmy` binary).

## Run it

From this directory:

```bash
# 1. Start moto and create a neglected account.
docker compose up -d moto
docker compose run --rm seed

# 2. Build Timmy (from the repository root) and scan the account.
(cd ../.. && go build -o /tmp/timmy ./cmd/timmy)
export AWS_ACCESS_KEY_ID=dummy AWS_SECRET_ACCESS_KEY=dummy AWS_EC2_METADATA_DISABLED=true
/tmp/timmy scan --config timmy.yaml --state-dir /tmp/timmy-demo-state

# 3. Read the report, then clean up.
less timmy-report/report.md
docker compose down
```

The seed creates:

| Resource | What is wrong with it |
|---|---|
| S3 bucket `demo-assets` | no versioning, no Block Public Access, no lifecycle rules |
| RDS `demo-db` | one Availability Zone, no backups, no deletion protection |
| Auto Scaling group `demo-asg` | one instance, one Availability Zone |
| one EBS volume | no snapshot |

A scan of this account finds 15 findings (3 critical, 8 high, 3 medium, 1 low) and writes two experiment drafts to `timmy-report/experiments/`. Nothing is run.

Your numbers can differ a little between moto versions.

## Notes

- `timmy.yaml` points the AWS scout at `http://localhost:5000`. The S3 Control API puts the account number in the host name (`123456789012.localhost`). Most systems resolve `*.localhost` to your own machine. If yours does not, add `127.0.0.1 123456789012.localhost` to `/etc/hosts`.
- `llm.enabled` is `false`, so the stories are deterministic and no API key is needed.
- moto never reports a root MFA device, so `aws.iam.root_no_mfa` always fires here. That is a moto quirk.
- To scan your own account instead, use real credentials with the read-only policy in [docs/iam](../../docs/iam/timmy-readonly-policy.json) and remove the `endpoint` line.
