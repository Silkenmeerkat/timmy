# Contributing to Timmy

Thanks for helping Timmy tattle on more infrastructure. This page is short on purpose. The rules at the top matter most.

## Ground rules

- **Go only.** Do not add Python or other languages to the repository.
- **Test first.** Write the failing test, run it, and see it fail for the right reason. Then write the least code that passes. Then tidy up. Commit the test (`test(area): ...`) before the code (`feat(area): ...`). Reviewers look at the order.
- **100% coverage that means something.** `make cover` must pass. Tests check behaviour: return values, findings, files, audit rows. A test with no assertion does not count. Do not keep dead code to dodge coverage.
- **Mutation testing keeps tests honest.** `make mutate PKG=./internal/foo` must reach at least 90% efficacy. Kill surviving mutants with a better test, or explain them in the pull request.
- **An integration test for every feature a user can see.** It lives in `test/integration/` (build tag `integration`) and runs the real binary.
- **Read-only.** Scouts never call anything that changes a cloud or a cluster. A test enforces this.
- **No prompt text in Go.** Instructions for a model live in Agent Skills under `skills/`.
- **Deterministic code.** Pass in the clock, the random source, file roots and HTTP clients. No `time.Now()` or global `rand` outside `cmd/`.
- **Tests use the standard `testing` package and `go-cmp`.** No testify. Unit tests run offline: no cloud credentials, no model keys.
- **Do not change `pkg/contracts/` or `test/integration/harness/` in a feature change.** Open an issue first.

## Commands

```bash
make test               # unit tests, offline, with the race detector
make test-integration   # real binary, Docker for some tests; RUN=Name picks tests
make cover              # unit + integration coverage merged, gated at 100%
make mutate PKG=./internal/checks/aws   # mutation testing for one package
make lint               # gofmt, go vet, golangci-lint
make ci                 # everything CI runs, except mutation
go run ./cmd/timmy skills lint          # after touching anything under skills/
```

Set `TIMMY_REQUIRE_DOCKER=1` to make integration tests fail instead of skip when Docker is missing. On a small machine, run `export GOFLAGS=-p=2` first, because a full build in parallel can run out of memory.

## Commit style

Small conventional commits: `type(area): what changed`. Types: `test`, `feat`, `fix`, `docs`, `refactor`, `chore`. Example: `test(checks-aws): detached EBS volume` then `feat(checks-aws): detached EBS volume`.

## Write a check in 40 lines

A check turns facts into findings. A scout collects facts (for example `ebs.volume` has a fact `attached`). A check only reads them. It never calls a cloud API, a model or the clock.

The rule here: an EBS volume that is not attached to anything.

**Step 1. Write the test. Run it. See it fail.**

```go
package mypack

import (
	"testing"
	"time"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestEBSDetached(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  int
	}{
		{"detached", false, 1},
		{"attached", true, 0},
		{"wrong type", "false", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "ebs.volume", ID: "vol-1"}
			fact, err := contracts.NewFact(res, "attached", c.value, "test", time.Unix(0, 0))
			if err != nil {
				t.Fatal(err)
			}
			got, err := ebsDetached(contracts.NewFactIndex(fact))
			if err != nil || len(got) != c.want {
				t.Fatalf("got %d findings, err %v; want %d", len(got), err, c.want)
			}
			if c.want == 1 && got[0].Evidence[0] != fact.ID {
				t.Errorf("evidence = %v, want [%s]", got[0].Evidence, fact.ID)
			}
		})
	}
}
```

`go test` fails to build: `ebsDetached` does not exist yet. That is the right failure.

**Step 2. Write the check.** About 40 lines:

```go
package mypack

import (
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var ebsDetachedMeta = contracts.CheckMeta{
	ID:              "aws.ebs.detached",
	Title:           "EBS volume is not attached to anything",
	Provider:        "aws",
	ResourceKinds:   []string{"ebs.volume"},
	DefaultSeverity: contracts.SeverityLow,
	Tags:            []string{"hygiene"},
	Docs:            "A detached volume costs money and is often forgotten. Snapshot it, then delete it or attach it.",
}

func init() { check.Register(check.Func(ebsDetachedMeta, ebsDetached)) }

func ebsDetached(ix *contracts.FactIndex) ([]contracts.Finding, error) {
	var out []contracts.Finding
	for _, res := range ix.ByKind("ebs.volume") {
		fact, ok := ix.Value(res, "attached")
		if !ok {
			continue // no fact means unknown, never a finding
		}
		if attached, isBool := fact.Bool(); !isBool || attached {
			continue
		}
		f, err := check.FindingFor(ebsDetachedMeta, res, []string{fact.ID},
			res.ID+" is not attached to an instance.",
			"Nothing breaks, but the volume is paid for and may hold data nobody owns.",
			"Snapshot the volume, then delete it or attach it.", "")
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}
```

Things to notice:

- `ID` is `provider.service.rule`, lowercase. Never change an id after release.
- A missing or wrongly typed fact means "unknown". It produces no finding. Absence is not a violation.
- `fact.ID` goes into the evidence. A finding with no evidence is rejected by `check.FindingFor`.
- `check.Register` panics on bad metadata, so a typo shows up at startup.
- The last argument of `FindingFor` is an optional experiment hint: an action id from `internal/experiments/catalog.yaml`, or `""`.

**Step 3. Run the test and see it pass.** Then add the edge rows that matter: a missing fact, several volumes, a null value. Run `make mutate PKG=./internal/checks/aws` (your package) and fix survivors. Mutation testing will complain if you never test the boundary.

**Step 4. Wire it in.**

- In this repository, put the files in `internal/checks/aws/` (or `k8s/`). The package already has helpers that shorten the code. Read [rds_single_az.go](internal/checks/aws/rds_single_az.go) for the house style, including Terraform remediation text.
- Add an integration test in `test/integration/` that scans a fixture and expects your check id.
- Regenerate the check list: `go run ./cmd/timmy checks list --format md > docs/CHECKS.md`. A test fails if you forget.
- In your own pack, put the package anywhere and add a blank import (`_ "example.com/mypack"`) to `cmd/timmy/packs.go`, then `go build ./cmd/timmy`. A public entry point so packs do not need a fork is planned.

A scaffolder writes a starting test and check for you:

```bash
go run ./skills/authoring-timmy-checks/scripts/newcheck \
  -id aws.ebs.detached -kind ebs.volume -fact attached -severity low -out internal/checks/aws
```

The Agent Skill at [skills/authoring-timmy-checks/](skills/authoring-timmy-checks/SKILL.md) holds the same guidance for AI coding assistants, with more worked examples (a boundary check, a serious check, a multi-fact check).

## Other changes

- **Skills.** Run `go run ./cmd/timmy skills lint`. See [docs/SKILLS.md](docs/SKILLS.md) for the rules and for how evals work.
- **Persona lines.** They must target configs, never people. See [docs/PERSONA.md](docs/PERSONA.md).
- **Safety.** Read [docs/SAFETY.md](docs/SAFETY.md) before touching scouts, the Referee, the kill switch or executors.
- **Docs.** `docs/CHECKS.md` is generated. Do not edit it by hand.
