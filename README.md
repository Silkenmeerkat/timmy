# Timmy

> *He wants your servers down. At least he tells you how.*

Timmy is an open source chaos engineering agent. He reads your AWS account, your Kubernetes clusters and your Terraform plans. He tells you how he would take them down, and how to stop him. He can also draft a controlled experiment for AWS FIS, Chaos Mesh or LitmusChaos.

Timmy has the attitude of a bratty ten-year-old genius. The jokes aim at your configs, never at people, and he drops them when the problem is serious.

**Status: v0.1 in development.** The scan, checks, reports, experiment drafts, Slack and the GitHub Action work. The Action has not yet run on a real GitHub runner. Nothing here is released yet, and Timmy never runs an experiment: in v0.1 he only reads and writes drafts. See the [roadmap](#roadmap).

## What it looks like

A scan of a Terraform plan with a few bad settings (`demo/run.sh` runs this offline, with no cloud credentials and no LLM key):

```console
$ timmy scan --plan plan_bad.json --default-env staging
Scanned terraform: 47 facts, 16 findings (critical 3, high 9, medium 3, low 1)
Since last time: 16 new, 0 seen again, 0 fixed
Drafts: 4 written, 0 refused by the Referee, 0 skipped
Grade: F (0/100)
Report: timmy-report/report.md
```

The report starts with the top stories. At attitude 2 ("brat") a plain finding sounds like this:

> Called it. aws_db_instance.reader sits in one place: aws_db_instance.reader has no Multi-AZ standby. When it blinks, An Availability Zone failure takes this database, and everything that depends on it, offline. Fix: Enable Multi-AZ: `# in aws_db_instance.reader multi_az = true`.

A serious finding, such as a public bucket or no backups, drops the jokes:

> Not joking: aws_db_instance.main: Automated backups are turned off on aws_db_instance.main (retention is 0 days), so point-in-time recovery is unavailable. Blast radius: If the database is corrupted, deleted or overwritten, its data cannot be recovered. Fix: Turn automated backups on: `backup_retention_period = 7`.

## Quickstart

Install with Go 1.26 or newer:

```bash
go install github.com/Silkenmeerkat/timmy/cmd/timmy@latest
```

Other ways:

- **Release binary.** CI builds static binaries for Linux and macOS (amd64 and arm64) on every change. Download one from a CI run. There is no tagged release yet.
- **Docker.** CI builds the image but does not publish it yet. Build it yourself: `docker build --target nonroot -t timmy .` then `docker run --rm timmy version`.

Scan a Terraform plan. This needs no cloud access:

```bash
terraform show -json tfplan > plan.json
timmy scan --plan plan.json --default-env staging
```

`--default-env` names the environment for resources that have no `env` tag. Timmy refuses to draft experiments for resources with no known environment.

Other commands:

```bash
timmy scan --only aws          # scan your AWS account (read-only credentials)
timmy scan --only k8s          # scan the clusters in your kubeconfig
timmy report --attitude 0      # re-render the last scan, serious mode
timmy checks list              # the 30 checks, also in docs/CHECKS.md
timmy draft <finding-id> --findings f.json --facts facts.json
timmy grounded                 # kill switch: every command refuses until `timmy ungrounded`
timmy skills lint              # check the Agent Skills that hold Timmy's instructions
```

A minimal `timmy.yaml`. Every key is optional:

```yaml
level: 1               # 0 tattletale, 1 dare
attitude: 2            # 0 report card, 1 smirk, 2 brat, 3 tantrum
llm:
  enabled: false       # no model needed; stories are written from the checks
environments:
  staging: {}
  prod:
    protected: true    # the Referee refuses to draft against it
scouts:
  terraform:
    enabled: true
    state_files: [plan.json]
outputs:
  formats: [md, html, json, sarif]
  out_dir: ./timmy-report
```

Timmy reads `timmy.yaml` from the current directory. Unknown keys are errors, so a typo cannot silently change safety settings. Secrets never go in this file: API keys come from environment variables.

Try the demos:

- `make demo` runs a scan of a Terraform plan, offline.
- [examples/demo-aws](examples/demo-aws): a fake AWS account (moto) in Docker.
- [examples/demo-k8s](examples/demo-k8s): a kind cluster with fragile workloads.

## Safety model

Timmy is built so that a mistake, a bad model answer or a hostile resource name cannot break anything.

1. **The model proposes, the Referee decides.** Model output is only parsed into typed data. It is never run, never passed to a shell and never used as a cloud call.
2. **Read-only.** Scouts only list and get. A test scans their source and fails on any call that could change something. Read-only [IAM policy](docs/iam/timmy-readonly-policy.json) and [Kubernetes RBAC](docs/rbac/timmy-viewer.yaml) are provided.
3. **No finding without evidence.** Every finding cites the facts it came from. Stories that cite facts that do not exist are dropped.
4. **Untrusted text stays data.** Resource names and tags go to the model inside escaped `<data>` blocks. The Referee reads only structured fields.
5. **Only catalog actions, never destructive ones.** Drafts can only use actions in an embedded catalog.
6. **Kill switch.** `timmy grounded` makes every other command refuse until `timmy ungrounded`.
7. **Append-only audit log** of policy decisions, drafts and scans.
8. **Executors are stubs.** In v0.1 nothing can run an experiment.

The full threat model, with the code and tests behind each rule, is in [docs/SAFETY.md](docs/SAFETY.md).

## Permission levels

| Level | Name | What Timmy may do |
|---|---|---|
| 0 | Tattletale (default) | Scan and report. |
| 1 | Dare | Also write experiment drafts, after the Referee approves. Drafts are files. Nothing runs. |
| 2 | Supervised | Not available in v0.1. A config that asks for it fails to load. |
| 3 | Unleashed | Not available in v0.1. A config that asks for it fails to load. |

## Attitude dial

`attitude` (or `--attitude`) sets how much personality the report has.

| Attitude | Name | Style |
|---|---|---|
| 0 | report card | No persona. Plain and professional. |
| 1 | smirk | Dry, a little smug. |
| 2 | brat | Cheeky. The default demo setting. |
| 3 | tantrum | Loud. Findings seen again and again get louder. |

Serious findings (data loss, exposure) always use plain language. Persona text is linted: it must not insult people. See [docs/PERSONA.md](docs/PERSONA.md).

## Bring any model

The model only ranks findings and writes the stories. The checks are plain code and need no model, so `llm.enabled: false` gives a complete report.

- **Anthropic.** `llm.models: [anthropic/<model>]`, key in `ANTHROPIC_API_KEY`.
- **OpenAI-compatible.** OpenAI, Ollama, vLLM, OpenRouter and a LiteLLM proxy all work. Use `openai/<model>`, `openrouter/<model>` or your own prefix, with `llm.endpoints` pointing at the base URL. The key comes from `<PREFIX>_API_KEY`.
- **Cost control.** `llm.budget_usd_per_scan` caps spend. A router picks between models based on how well each did, and a model only gets a job after it passes that skill's evals.

If no model is available, Timmy falls back to deterministic stories and still finishes the scan. All prompts live in Agent Skills under [skills/](skills/), not in Go code. See [docs/SKILLS.md](docs/SKILLS.md).

## Checks

30 checks: 20 for AWS and 10 for Kubernetes. Terraform plans are checked with the AWS rules. The full list is in [docs/CHECKS.md](docs/CHECKS.md). To add one, see [CONTRIBUTING.md](CONTRIBUTING.md).

## Slack

Timmy can post scan summaries to Slack and take `/timmy grounded` and `/timmy status`. See [docs/SLACK.md](docs/SLACK.md).

## GitHub Action

Timmy can comment on pull requests that change Terraform and upload SARIF to code scanning. See [docs/GITHUB_ACTION.md](docs/GITHUB_ACTION.md).

## Roadmap

- **v0.1 (now).** Read-only scans of AWS, Kubernetes and Terraform plans. 30 checks. Reports in Markdown, HTML, JSON and SARIF. Experiment drafts. Slack and a GitHub Action.
- **v0.2.** Real executors behind the Referee: AWS FIS, Chaos Mesh and LitmusChaos, with stop conditions and human approval. Levels 2 and 3. Comparing results to the hypothesis.
- **Later.** More checks and community check packs, a public entry point so packs can build their own `timmy` without forking, more clouds.

## Development

Go 1.26+, Docker for integration tests. See [CONTRIBUTING.md](CONTRIBUTING.md) and [docs/PLAN.md](docs/PLAN.md).

```bash
make test               # unit tests
make test-integration   # drives the real binary
make cover              # merged coverage, gated at 100%
make ci
```

Licensed under Apache-2.0.
