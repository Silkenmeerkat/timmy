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
