# Contributing to Timmy

Thanks for helping Timmy tattle on more infrastructure.

## Ground rules

- **Test-driven development, always.** Write the failing test first, see it fail, then write the code. Commit the test (`test(area): …`) before the implementation (`feat(area): …`).
- **100% coverage, and it must mean something.** `make cover` must pass. Tests assert behaviour; mutation testing (`make mutate`) keeps them honest.
- **Integration tests for features.** Anything a user can see gets a test in `test/integration/` that drives the real binary.
- **Read-only.** Scouts never call mutating APIs. A safety test enforces this.
- **No prompt text in Go.** LLM instructions live in Agent Skills under `skills/`.

## Setup

```bash
make test               # unit tests
make test-integration   # needs Docker
make ci                 # everything
```

A "write a check in 40 lines" tutorial will land with the first check packs.
