# Decisions log

Format: `D-NNN — title` then context, decision, consequences. Work packages append under their own heading.

## Orchestrator

### D-000 — Go instead of Python
The original plan targeted Python 3.12. The project owner chose Go. docs/PLAN.md is the Go port and the plan of record; docs/PLAN_ORIGINAL_PYTHON.md is kept for history only.

### D-001 — OPA embedded, single policy engine
The original plan ran Rego via an external `opa` binary with a hand-written Python fallback and a parity suite. In Go, OPA is a library, so policies are embedded and evaluated in-process. There is one engine; the parity suite is dropped. Rule tests are table-driven against that engine.

### D-002 — Community check packs are compiled in
Python entry-point discovery has no Go equivalent without plugins (`plugin` is Linux-only and fragile). Packs register via `init()` and are linked with a blank import in `cmd/timmy/packs.go`. A "build your own timmy" recipe will be documented. Declarative (YAML/Rego) checks may come later.

### D-003 — Test stack
stdlib `testing` + `go-cmp`. Integration tests use build tag `integration`, `testcontainers-go` (moto, k3s, Postgres) and a binary built with `go build -cover`, merged with unit coverage via `go tool covdata`. Gate is 100% statement coverage; mutation testing with gremlins targets ≥ 90% efficacy.

### D-004 — LLM providers without LiteLLM
Anthropic (native SDK) and an OpenAI-compatible provider. The OpenAI-compatible one covers OpenAI, Ollama, vLLM, OpenRouter and a LiteLLM proxy, which preserves "any model". Pricing comes from a config table since there is no LiteLLM cost database.

### D-005 — Skill validators are Go packages
`skills/<name>/scripts/validate.go` (package `validate`) exports `Validate(output any) []string`; Timmy registers them at compile time. The lint's script rules are checked with `go/ast`.

### D-006 — SQLite driver
`modernc.org/sqlite` (pure Go) so the binary stays static and cross-compiles without cgo.

### D-007 — Executors return an error, not a panic
`executors.ErrExecutionDisabled` replaces Python's `NotImplementedError`.

### D-008 — Scout interface emits facts through a callback
`Collect(ctx, emit func(Fact)) error` lets scouts stream facts and lets the scan run scouts in parallel into a mutex-protected FactIndex.

### D-009 — Scout factories take internal config
`pkg/scout.Factory` receives `internal/config.Config`. External modules therefore cannot write scouts (they can write checks, the main community extension point). Revisit if community scouts become a goal.

### D-010 — Exit codes
0 ok · 1 error · 2 usage · 3 grounded · 4 not implemented. `grounded`, `ungrounded`, `version`, `help` and shell completion work while grounded and skip config loading, so a broken config can never block the kill switch.

### D-011 — Kill switch fails closed
An unreadable, empty or corrupt `.timmy/GROUNDED` grounds Timmy. `touch .timmy/GROUNDED` is a valid way to ground him.

### D-012 — Tool versions pinned for Go 1.26
Tools live in `tools/go.mod` and run with `go tool -modfile=tools/go.mod`. The newest gremlins and go-test-coverage need Go 1.27, so they are pinned to gremlins v0.6.0 and go-test-coverage v2.19.0. Bump when the project moves to Go 1.27.

### D-013 — Mutation testing settings and switch style
gremlins needs `--timeout-coefficient 30` (its default timeout is derived from a very fast coverage run and kills most mutants as "timed out"). gremlins cannot see conditions written as `case cond:` in an untagged switch (Go coverage blocks start after the colon), so validators use sequential `if` statements instead of untagged switches.

### D-014 — Coverage exclusions live in .testcoverage.yml
The original "coverage-exceptions.txt" idea is replaced by the `exclude` list in `.testcoverage.yml` (only `test/` and `tools/`). Any new entry needs a justification comment and orchestrator approval.

## WP-O
- **Reward normalisation:** `reward = clip(success - cost_weight*min(1, cost_usd/0.05) - latency_weight*min(1, latency_ms/30000), 0, 1)`. The two scales are exported constants (`router.CostScaleUSD`, `router.LatencyScaleMS`), not config fields, because config is frozen; revisit if operators need to tune them. Both weights default to 0, so success alone drives routing until opted in.
- **Posterior:** uniform Beta(1,1) prior plus the last `window` outcomes per (job, model); each outcome adds `r` to alpha and `1-r` to beta. Models with no history therefore have a wide posterior and get tried.
- **Explore floor:** the leader is the eligible model with the highest posterior mean. With probability `explore_floor` a non-leader is chosen uniformly; otherwise one Beta draw per eligible model, highest wins. So the leader never gets more than `1 - explore_floor` of traffic.
- **Qualification gate:** eligible iff the latest eval result for (job, model) has `passed/total >= 0.8` (`router.MinPassRate`). Until WP-Q exists the router reads the JSONL format documented in `internal/brain/router/doc.go` (`test/fixtures/router/eval_results.jsonl`): `{"skill","job","model","passed","total"}`. WP-Q should write exactly this (or replace `EvalResults` with an adapter that satisfies `router.Qualifications`).
- **Shadow models** (`llm.router.shadow`) are excluded from `Choose`, are not qualification-gated (their output is never used), and are exposed by `Router.Shadows()`. The caller runs them, scores the output and calls `Record`. A shadow's outcomes build its posterior, so promoting it is a config change.
- **No eligible model:** `Choose` returns an error wrapping `router.ErrNoEligibleModel`; callers fall back to deterministic output.
- **Seams:** `router.OutcomeStore` (`Record`, `Recent(job, model, n)`) is what WP-N must implement; `router.MemoryStore` is the in-memory version. Scorers take plain booleans/counts so the router imports no other WP.
- **`timmy models stats`:** reads outcomes from `--outcomes <file.jsonl>` (one `contracts.Outcome` per line) until M2 swaps in the database. It applies the configured window and weights and ranks models per job by posterior mean.
- **Gamma sampler** requires shape >= 1 (always true for the posteriors), so Marsaglia-Tsang needs no shape<1 boost branch.
