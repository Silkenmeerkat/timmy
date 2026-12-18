# Baseline without the skill

Scenarios: `scenarios.jsonl` (three: Terraform RDS backups, Kubernetes memory limit, serious public bucket).

How it is recorded and run, offline:

- `baseline/*.json` are FakeProvider fixtures holding the answers a model typically gives to the same input without this skill: destroy-and-recreate fixes, `force_destroy`, manifest fragments without `kind`, jokes on a serious finding. They were authored to represent those failure modes; re-record them from real models with `timmy skills eval` once that exists.
- `go test ./internal/brain/stories -run Eval -v` runs every scenario through the real pipeline (Runner, the skill validator) twice: against `test/fixtures/llm` (with the skill) and against `baseline/` (without), and asserts that the first passes and the second fails.

| Scenario | Without the skill | With the skill |
|---|---|---|
| terraform-rds-backup-retention | `terraform destroy` and `skip_final_snapshot = true` | pass |
| kubernetes-missing-memory-limit | fragment lacks `apiVersion` and `kind` | pass |
| serious-public-bucket | `force_destroy = true`, joking explanation | pass |
