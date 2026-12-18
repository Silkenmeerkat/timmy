# Timmy — repo guide for Claude

- Plan of record: docs/PLAN.md. Decisions log: docs/DECISIONS.md. Language is **Go** — do not introduce Python anywhere.
- Contracts in pkg/contracts/ are the shared interface. Do not change them inside a work package; propose changes to the orchestrator. Same for test/integration/harness/.
- Commands:
  - `make test` — unit tests (offline, no Docker)
  - `make test-integration` — integration tests (Docker; set TIMMY_REQUIRE_DOCKER=1 to fail instead of skip)
  - `make cover` — merged unit+integration coverage; must be 100%
  - `make mutate PKG=./internal/foo/...` — gremlins mutation testing; efficacy target ≥ 90%
  - `make lint` — gofmt, go vet, golangci-lint
  - `make ci` — everything CI runs
- **Strict TDD**: write the test, run it, see it fail for the right reason, then implement the minimum, then refactor. Commit `test(area): …` before `feat(area): …`.
- **100% meaningful coverage**: assert observable behaviour; no assertion-free tests; no dead code. The `exclude` list in .testcoverage.yml is orchestrator-only and should stay empty.
- **Integration tests for every feature** in test/integration/ (build tag `integration`), driving the real binary.
- Determinism: inject Clock, *rand.Rand, filesystem roots, HTTP clients. No time.Now()/global rand outside cmd/.
- Tests use stdlib testing + github.com/google/go-cmp. No testify.
- Unit tests run offline: no cloud creds, no LLM keys. Fakes of narrow interfaces, client-go fake, httptest, FakeProvider.
- Safety rules (docs/PLAN.md §2) are non-negotiable. The LLM never executes anything; only the Referee approves, only Executors act, and Executors are stubs in v0.1.
- All LLM instructions live in Agent Skills under skills/, written to https://platform.claude.com/docs/en/agents-and-tools/agent-skills/best-practices (docs/PLAN.md §4.2). Never put prompt text in Go. Run `go run ./cmd/timmy skills lint` after touching skills/.
