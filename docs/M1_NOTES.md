# M1 notes for work-package agents

Read this after CLAUDE.md and before docs/PLAN.md §6. It covers how M0 turned out and the seams between work packages.

## What M0 gives you

| Package | Use it for |
|---|---|
| `pkg/contracts` | All shared types. `NewFact`, `NewFinding`, `NewAuditEvent` compute ids; every type has `Validate()`. Fact values are JSON-normalised: read them with `Bool/Int/Float/Str/Strings/IsNull`. Frozen. |
| `internal/config` | `config.Config`, `Default()`, `Parse`, `LoadFile`, `EnvironmentForAWSAccount/K8sContext`. Add no fields; ask the orchestrator if you need one. |
| `internal/audit` | `audit.Sink` interface, `audit.Discard`, `audit.Recorder` (great in tests). |
| `internal/registry` | Generic name→value registry (panics on duplicates). |
| `pkg/scout` | `Scout` interface, `Env{Clock, Audit}`, `Register(name, Factory)`. |
| `pkg/check` | `Check` interface, `Register(c)`, `Lookup`, `All`. WP-D extends this package. |
| `internal/render` | `Report`, `Grudge`, `Renderer`, `Register`. WP-I implements renderers. |
| `internal/skills` | `SkillMeta`, `LoadedSkill`, `Validator`, `Loader` interfaces. WP-Q implements. |
| `internal/cli` | `cli.Register(name, func(*cli.Deps) *cobra.Command)` replaces the M0 stub of that name. `Deps` has Config, StateDir, Clock, Audit, Actor, Stdout, Stderr. Exit codes in `cli.Exit*`. |
| `internal/executors` | Refusing stubs. Do not touch. |
| `test/integration/harness` | `harness.Run(t, dir, env, args...)` runs the `-cover` binary; `harness.RequireDocker(t)`; `harness.WantCode`. Orchestrator-owned: put extra helpers in your own `test/integration/<area>_*.go` files (build tag `integration`). |

## Rules recap

- TDD with visible history: `test(<area>): …` commit (failing) before `feat(<area>): …`.
- 100% statement coverage on your packages from `make cover` (unit and integration are merged; in-process integration tests count too).
- `make mutate PKG=./internal/<yours>` ≥ 90% efficacy. Kill surviving mutants with real assertions. Avoid untagged `switch { case cond: }`; use `if` chains (gremlins can't see case conditions, see D-013).
- `make lint` clean (golangci-lint v2 config in repo).
- Inject time, randomness, filesystem roots and HTTP clients. No `time.Now()` outside `cmd/`.
- stdlib `testing` + `go-cmp`. No testify.

## Go toolchain and dependencies

- Local toolchain is **Go 1.26** with `GOTOOLCHAIN=local`. If the latest version of a dependency requires Go ≥ 1.27, pin the newest version that supports 1.26 (`go list -m -versions <mod>`) and log it in docs/DECISIONS.md.
- `go get` needs network: run it with the sandbox disabled.
- go.mod/go.sum will conflict across branches; that's expected, the orchestrator resolves it with `go mod tidy` on merge. Only add dependencies you use.
- Docker-backed integration tests use `github.com/testcontainers/testcontainers-go` (moto: `motoserver/moto`, k3s: the testcontainers k3s module, Postgres: the postgres module). Call `harness.RequireDocker(t)` first.

## Shared files you may touch (one line / one section only)

- `cmd/timmy/packs.go`: one blank import of your package if it registers anything in `init()`. Keep the list sorted.
- `docs/DECISIONS.md`: append a `## WP-<X>` section at the end with your decisions.

## Seams between work packages

- **Skill validators (WP-G, WP-H, WP-L):** write `skills/<name>/scripts/validate.go` (package `validate`, `func Validate(output any) []string`, package doc comment, named constants with justification comments). Do NOT edit `internal/skills/` or `skills/embed.go`; WP-Q owns them and the orchestrator wires your validator into WP-Q's registry at merge. Test your validator in `skills/<name>/scripts/validate_test.go`.
- **Skill loading in WP-G/H/L code:** depend on the `skills.Loader` interface and use a small fake in tests.
- **Memory (WP-N)** implements `audit.Sink` plus a cache and outcome store. WP-G and WP-O define narrow interfaces for what they need (e.g. `Cache`, `OutcomeStore`) and use in-memory fakes; the orchestrator wires WP-N in at M2.
- **`timmy scan`** is wired in M2. Scout work packages (A, B, C) test their scouts in-process: unit tests with fakes, integration tests in `test/integration/` that run the scout package against a container (moto/k3s) or real fixture files. Don't register a `scan` command.
- **CLI commands owned in M1:** WP-D `checks`, WP-L `draft`, WP-O `models`, WP-Q `skills`. Register with `cli.Register` from your package's `init()` and add the blank import to `cmd/timmy/packs.go`. Test commands through the binary in `test/integration/`.
- **Fact keys (WP-A ↔ WP-C ↔ WP-E):** WP-A exports the canonical AWS key list as `aws.FactKeys` (map kind → []key) and also writes it to `test/fixtures/aws/fact_keys.json` (a test asserts the two match). WP-C's parity test reads the JSON file.

## Local workers (save tokens)

`pi-worker` runs a local Ollama model (qwen3-coder 30B, ~10k context) for bounded, verifiable tasks: generating fixture JSON/YAML, boilerplate tables, a single small test file, summarising command output. Usage: `pi-worker Worker -- "<tight brief naming exact files and an acceptance command>"` (run with the sandbox disabled). It is slow, has a small context, can stop early and may claim success without doing everything, so always verify its diff and rerun the acceptance check yourself. Ten agents share one Ollama server, so use it for chunky routine pieces, not one-liners. Never give it safety-critical code.

## When you finish

1. `make lint && go test ./<your paths>/... && make test-integration RUN=<YourTests> && make cover` (`make cover` may fail on other packages' gaps only if they exist on main; yours must be 100%).
2. `make mutate PKG=./<each of your packages>`.
3. Commit everything on your worktree branch. Do not push, do not merge.
4. Report: branch name, files, tests, coverage per package, mutation efficacy per package, decisions logged, and follow-ups for the orchestrator (especially seam work: validator wiring, contract/config changes you'd like).
