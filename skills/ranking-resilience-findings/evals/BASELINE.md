# Baseline without the skill

Scenarios: `scenarios.jsonl` (three: serious exposure first, chain, blast radius over severity).

How it is recorded and run, offline:

- `baseline/*.json` are FakeProvider fixtures holding the answers a model typically gives to the same input without this skill: severity-only ordering, no chaining, invented fact ids, jokes in `voice`. They were authored to represent those failure modes; re-record them from real models with `timmy skills eval` once that exists.
- `go test ./internal/brain/rank -run Eval -v` runs every scenario through the real pipeline (Runner, the skill validator, citation validation) twice: against `test/fixtures/llm` (with the skill) and against `baseline/` (without), and asserts that the first passes and the second fails.

| Scenario | Without the skill | With the skill |
|---|---|---|
| serious-exposure-first | invented fact id, `voice` set, related RDS findings not merged | pass |
| chain-open-security-group-to-public-database | security group and database reported separately, IAM role ranked last by order only | pass |
| blast-radius-over-severity | dev bucket ranked above production database by raw severity | pass |
