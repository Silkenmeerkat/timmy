---
name: authoring-timmy-checks
description: Guides writing a deterministic Timmy check with CheckMeta, fact-cited findings, fixtures and tests written first. Use when adding, changing or reviewing a check in internal/checks or a community check pack.
---

# Authoring Timmy checks

A check turns Facts into Findings. It is plain Go, deterministic, and never calls a cloud API or an LLM. Scouts collect Facts; checks only read them.

## MUST rules

- Write the failing test first, see it fail for the right reason, then implement. Commit `test(...)` before `feat(...)`.
- Every Finding cites at least one Fact id in `Evidence`. No evidence, no Finding.
- A missing Fact means "unknown": emit no Finding for it. Never treat absence as a violation.
- No `time.Now()`, global randomness, network or file access inside a check.
- The check id is `provider.service.rule` in lowercase, for example `aws.rds.backup_retention`. Never change a released id.
- `CheckMeta.Docs` explains why the rule matters and how to fix it. Finding `Remediation` is concrete.

## Workflow

Copy this checklist and tick it off:

```
- [ ] 1. Name the rule: id, resource kind, the fact key that proves it
- [ ] 2. Scaffold: go run ./skills/authoring-timmy-checks/scripts/newcheck -id ... -kind ... -fact ...
- [ ] 3. Fill the test table with real violating and compliant values (red)
- [ ] 4. Implement the check until the table passes (green)
- [ ] 5. Add edge rows: fact absent, null, wrong type, several resources
- [ ] 6. Add a fixture under test/fixtures/<provider>/ and an integration test
- [ ] 7. make lint, make cover, make mutate PKG=./internal/checks/...
```

The scaffolder in [scripts/newcheck/main.go](scripts/newcheck/main.go) writes `<rule>.go` and `<rule>_test.go`. It is run by developers, never by Timmy. The generated test fails until the check is implemented.

## Anatomy

```go
var rdsBackupMeta = contracts.CheckMeta{
	ID:              "aws.rds.backup_retention",
	Title:           "RDS backups kept too briefly",
	Provider:        "aws",
	ResourceKinds:   []string{"rds.db_instance"},
	DefaultSeverity: contracts.SeverityHigh,
	Docs:            "Short retention limits point-in-time recovery. Set at least 7 days.",
}

func init() { check.Register(check.Func(rdsBackupMeta, rdsBackup)) }
```

`check.Register` panics on invalid metadata, so mistakes surface at startup. Link the package from `cmd/timmy/packs.go` with a blank import so `init` runs.

Inside the function, loop over `facts.ByKind(kind)`, read with `facts.Value(res.ID, key)`, and decide with the typed accessors `Bool`, `Int`, `Float`, `Str`, `Strings` and `IsNull`. Build Findings with `check.FindingFor(meta, res, evidence, detail, blast, remediation, hint)`, which validates them.

## Choosing fields

- Severity: `critical` for data loss or total outage risk, `high` for single points of failure, `medium` for degraded recovery, `low` for hygiene. Config can override it later; do not hard-code environment logic.
- `Serious: true` only when the persona must drop the jokes and use plain language (data loss, security exposure).
- `BlastRadius` states what breaks and for whom, in one sentence, from the Facts.
- `ExperimentHint` is an action id from the experiment catalog, or empty.

## Testing

Use stdlib `testing` and `go-cmp`. Build Facts with `contracts.NewFact` and `contracts.NewFactIndex`. Assert on the returned Findings: count, id, severity, and `Evidence` equal to `contracts.FactID(resource, key)`. Table-test every branch, including the absent, null and wrong-type Fact cases. Mutation testing (`make mutate`) must reach 90 percent, so assert exact boundaries such as the retention value 7 versus 6.

Worked examples, including a serious check and a multi-fact check, are in [EXAMPLES.md](EXAMPLES.md).
