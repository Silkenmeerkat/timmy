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

## WP-D

### D-D1 — Check engine semantics
`engine.Run(ctx, facts, cfg, checks)` runs checks sequentially in the given order (`check.All()` is sorted by id, so scans are deterministic) and returns `([]Finding, []CheckError)`. Disabled checks are skipped silently. Severity overrides replace `Finding.Severity` before validation. A check that returns an error, panics, emits an invalid finding, or emits a finding whose `CheckID` is not its own contributes no findings at all and yields one `CheckError`. Duplicate finding ids: the first wins. Output order: severity desc, title, id. After ctx cancellation each not-yet-started enabled check is reported with `ctx.Err()`; running checks are not interrupted (checks are pure functions over an in-memory index).

### D-D2 — `checks list` lives in internal/checks/engine
The command registers itself via `cli.Register` from the engine package's `init()` (blank import in `cmd/timmy/packs.go`). Formats: `table` (default), `md` (stable, for generating docs/CHECKS.md), `json`. An unknown `--format` exits 1 because `cli.withCode` is unexported (see follow-ups).

### D-D3 — "Build your own timmy" (community check packs)
Community packs are ordinary Go modules that register checks from `init()` (`check.Register(check.Func(meta, fn))`) and are linked in at compile time (D-002). Recipe: clone/fork timmy, add the pack's blank import to `cmd/timmy/packs.go` (e.g. `_ "github.com/example/timmy-checks-acme"`), `go get` it, then `go build -o timmy ./cmd/timmy`. `timmy checks list` shows the pack's checks. `internal/cli` is not importable from other modules, so a pack author cannot write their own `main` yet; revisit by exposing a public entry point if community packs take off.
## WP-M

### D-M1 — Referee API and fail-closed behaviour
`referee.Evaluate(ctx, req, cfg, rctx)` always returns a `PolicyDecision`. On any OPA preparation/evaluation error, undefined result, malformed result or audit failure the decision is a denial with a `DENY referee: ...` / `DENY audit: ...` reason and a non-nil error is returned alongside it. `Context` carries `KillSwitch killswitch.State`, `Catalog map[string]struct{}` (no import of internal/experiments), `Now time.Time` and `Audit audit.Sink` (nil discards). The query is prepared once (`sync.OnceValues`). Every evaluation emits a `policy.decision` audit event (actor `timmy`, timestamp `rctx.Now`) with request/finding id, action, environment, verdict, level and all reasons. An event that cannot be recorded denies the request (no unaudited approval).

### D-M2 — Reason format and rule ids
Each reason is `PASS|FAIL|INFO <rule_id>: <message>` followed by a final `ALLOW decision: draft only` or `DENY decision: N rule(s) failed`. Rule ids: level_min, level_max, catalog, targets_present, deny_tags, protected_env, capacity, duration, stop_conditions, kill_switch, business_hours. Rules pass only on positive evidence, so malformed input fails closed inside Rego too. Reasons never echo request strings (action, ids, tag values); deny-tag hits are reported by target index.

### D-M3 — business_hours_only is informational
Drafts do not run, so being outside Mon-Fri 09:00-17:00 (wall clock of `Context.Now`'s location) yields an `INFO business_hours` reason and never denies a draft. It is intended to gate execution in M3.

### D-M4 — Additions beyond the original nine rules
(a) A request with no targets is denied (`targets_present`); (b) `max_capacity_pct < 1` and `duration_s < 1` are denied alongside the upper limits; (c) protected-environment check covers both the request environment and each target's environment; protected set is `cfg.Environments[*].Protected`. `policy.allow_tags` is not consulted in v0.1.

### D-M5 — OPA dependency
`github.com/open-policy-agent/opa` v1.23.3 (module path `.../opa/v1/...`), Rego v1 syntax. Rego unit tests (`policies/timmy_test.rego`) run through OPA's `tester` package from a Go test; gremlins cannot mutate Rego, so Rego boundary mutations were verified manually (13/13 killed).

## WP-C

### D-C1 — Terraform JSON parsed with hashicorp/terraform-json v0.29.0
State and plan documents are decoded with `github.com/hashicorp/terraform-json` (`tfjson.State`, `tfjson.Plan`), which also validates `format_version`. A document with `planned_values` is a plan, anything else is a state. Only managed resources are mapped; data sources are skipped.

### D-C2 — Kinds and keys mirror the AWS scout; parity is tested
Kinds: `rds.db_instance`, `rds.db_cluster`, `s3.bucket`, `ec2.autoscaling_group`, `elasticache.replication_group`, `ec2.nat_gateway`. Keys follow the original WP-A spec (`backup.retention_days`, `backup.pitr_enabled`, `multi_az`, `read_replicas.count`, `versioning.status`, `public_access_block.*`, `lifecycle.rules_count`, `object_lock.enabled`, `azs`, `num_nodes`, ...). Until WP-A's `test/fixtures/aws/fact_keys.json` exists, the parity test reads `test/fixtures/terraform/aws_fact_keys.json`, which is a stand-in derived from the spec; it prefers the AWS file when present. The test fails if Terraform emits a kind or a key (other than `tf.*`) that the AWS list lacks, so any naming drift between WP-A and WP-C surfaces at merge. The stand-in file can be deleted once WP-A merges.

### D-C3 — Unknown values make no claim
In a plan, attributes that are unknown until apply (`after_unknown`) produce no fact, rather than a default that could trigger a false finding. Examples: `backup_retention_period` unknown yields neither `backup.retention_days` nor `backup.pitr_enabled`; an ASG with no `availability_zones` (spread defined by subnets) yields no `azs`. Absent-but-known attributes use Terraform defaults (booleans false, retention 0, health check `EC2`, NAT connectivity `public`).

### D-C4 — S3 sub-resources are joined to their bucket
`aws_s3_bucket_versioning`, `_public_access_block` and `_lifecycle_configuration` join to a bucket by `bucket` name (matching the bucket's `bucket` or `id`), or, when the name is unknown until apply, by the references in the plan's `configuration` (module-prefixed). First joined resource wins. With no joined resource the bucket reports `versioning.status` from the legacy inline `versioning` block (else `Disabled`), `public_access_block.*` false and `lifecycle.rules_count` 0. `encryption.enabled` is deliberately not emitted: S3 encrypts by default and `aws_s3_bucket_server_side_encryption_configuration` is not in scope, so absence would be a false negative.

### D-C5 — tf.source carries file and address, not line numbers
`terraform show -json` contains no source positions. The `tf.source` fact holds `file` (the input path), `document` (state|plan), `address`, `type`, `module` and plan `actions`. SARIF output can map the address to a line later using the HCL files; the scout never reads `.tf` sources.

### D-C6 — Failures are per file
A file that cannot be read or parsed is reported in the joined error returned by `Collect`; facts from the other files are still emitted. `New` fails when `state_files` is empty or no clock is supplied.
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
## WP-Q

- **Loader type:** `skills.FSLoader` implements the frozen `skills.Loader` interface. Sources are the embedded `skills/` filesystem plus each `skills.paths` directory opened with `os.OpenRoot`. A later source replaces an earlier skill of the same name, so a checkout's `skills/` overrides the embedded copy during development. A skill whose frontmatter `name` differs from its directory is not loaded (lint reports it).
- **`ReadFile`** rejects absolute paths, `..`, directories and any symlink along the path (even one that stays inside the root), on top of the `os.Root` guarantee.
- **`LoadedSkill.AlwaysInline`** holds relative paths of reference files (read them with `ReadFile`). A SKILL.md line ending in `<!-- timmy:always-inline -->` after a markdown link marks the file; the marker is stripped from `Body`.
- **Job mapping** is a fixed table in `internal/skills/jobs.go` (`SkillForJob`, `JobsOf`). `SkillMeta.Job` is the first job of the skill.
- **Validators:** `skills.RegisterValidator(skill, v)` (panics on duplicates). `Validate` fails closed: no validator, a panic or a timeout (`ValidatorTimeout`, 5 s) each yield a message. The orchestrator wires `skills/<name>/scripts/validate.go` of WP-G, WP-H and WP-L by calling `RegisterValidator` at startup.
- **Lint scope:** embedded skills ship no Go files, so script rules and links under `scripts/` are checked only for on-disk sources. Rule ids and severities are listed in docs/SKILLS.md. Warnings: `name-gerund`, `body-long`.
- **Eval provider seam:** `skills.Provider` is `Complete(ctx, skills.Request) (string, error)`. WP-G's `providers.Provider` does not satisfy it directly; the orchestrator adds a small adapter and calls `skills.SetProviderFactory`. Until then `timmy skills eval` needs `--replay <file>` (a JSON map of scenario id to output text).
- **Qualification records** are exactly the router's `EvalResult` JSONL (`skill, job, model, passed, total`), appended to `<state-dir>/skill-evals.jsonl` (`--results`), one line per job the skill serves. No-skill baselines go to `<state-dir>/skill-baselines.jsonl` and never qualify a model. Skills with no job record nothing. `EVAL_RESULTS.md` is regenerated from the latest record per model in both files and needs an on-disk skill directory.
- **Fixtures** live in `test/fixtures/skills/testdata/` (the `testdata` name keeps the Go tool from compiling the fixture validators).
- **Scaffolder:** logic lives in `internal/skills/newcheck` (testable, 100% covered); `skills/authoring-timmy-checks/scripts/newcheck/main.go` is a thin `main`. The generated test starts red on purpose.
- **Mirror:** `.claude/skills/authoring-timmy-checks/` is a byte-for-byte copy of `skills/authoring-timmy-checks/`, enforced by `TestClaudeCodeCopyOfAuthoringSkillIsInSync`.
- **Eval scenario shapes (WP-H, WP-L reconciliation).** `evals/*.jsonl` accepts both our `{"id","input","checks"}` and the Anthropic best-practices shape `{"id","skills","query","input","expected_behavior"}` used by `writing-timmy-voice` and `drafting-chaos-experiments`. For the latter the user message is `query` + blank line + `input` (objects as compact JSON), `expected_behavior` is reviewer-facing rubric text, and with no explicit `checks` the skill's registered validator is the pass/fail check (JSON outputs are decoded, text outputs are passed as text). Extra fields (`skills`, `attitude`, `serious`) are ignored. Those two skills therefore only score once the orchestrator registers their validators.


## WP-H

### D-H1 — Fallback templates carry four placeholders
Every `lines.yaml` template must contain `{resource}`, `{evidence}`, `{blast}` and `{fix}` so that each jab names all four. `ParseLines` rejects anything else and also runs `Lint` on every template. Evidence is the Finding's `Detail`; resource is `Resource.ID`.

### D-H2 — Serious fallback is a fixed plain template, never escalated
Serious findings render `Not joking: <resource> <evidence>. Blast radius: <blast>. Fix: <fix>.` at any attitude and are not grudge-escalated.

### D-H3 — Validator accepts several shapes
`skills/writing-timmy-voice/scripts.Validate` takes a string, `Voiced{Text, Serious}`, a map with `text` and optional `serious`, a `contracts.Story` or a `contracts.StoryBatch`. Stories carry no serious flag, so story text is linted as non-serious. It adds no rules of its own: it calls `persona.Lint`.

### D-H4 — Slur list is stored as sha256 hashes
Slur tokens are matched by hash of the lowercase token so the repository carries no slurs in plaintext.

### D-H5 — Attitude sections are `## Level N` headings in ATTITUDES.md
`persona.Voice.Guide` reads ATTITUDES.md through `skills.Loader.ReadFile` and extracts the `## Level N` section; serious findings load SERIOUS.md instead; attitude 0 never touches the loader.
## WP-N

- **Portable schema, no auto-increment.** Integer keys (scans, audit_events, router_outcomes, skill_evals) are allocated as `MAX(id)+1` under a store mutex, timestamps are BIGINT unix nanoseconds, JSON documents are TEXT. One migration set runs unchanged on SQLite and Postgres (proved by the shared `internal/memory/storetest` suite). Trade-off: a single writer process per database; two processes writing concurrently to Postgres could collide on a key (primary key makes it fail loudly, not corrupt).
- **Migrator.** Embedded `migrations/*.sql`, split on `;`, one transaction per migration, `schema_migrations(version, applied_at)`.
- **Findings history.** Finding ids are stable (check+resource), so `findings` is one row per id with first_seen/last_seen/times_seen/status. Open findings absent from a scan become `fixed`; a fixed finding that returns reopens; `Dismiss`ed findings stay dismissed. Re-recording the same scan does not double count. A scan that only covers some providers would mark the others fixed: callers should record per full scan.
- **Router seam.** `*Store` satisfies `router.OutcomeStore` (`Record`, `Recent`) and `audit.Sink`. Skill evals use the router's `{skill, job, model, passed, total}` shape. Cache values are strings.
- **Audit.** `AuditLog` exposes only `Append` and `Events`; a reflection test pins that, and a recording-driver test asserts no mutating SQL touches audit_events.
- **Test seams.** `jsonMarshal` and `migrationSource` are package vars so tests can inject failures; a fault-injecting `database/sql` driver fails every DB step in turn to cover and verify all error paths.
## WP-L

### D-L01 — Package layout
`internal/experiments` (catalog, embedded `catalog.yaml`), `internal/experiments/renderers` (FIS, Chaos Mesh, Litmus, Toxiproxy), `internal/experiments/draft` (`For`, `Refine`, the `draft` command). The skill validator at `skills/drafting-chaos-experiments/scripts/validate.go` calls `experiments.Default().Validate` and `experiments.CheckHypothesis`.

### D-L02 — Catalog extras
Each action also has `alt_engines` (Litmus for `k8s.pod_kill`, `k8s.cpu_stress`, `k8s.network_delay`, selectable with `timmy draft --engine litmus`), a `hypothesis` template (`{resource}`, `{duration}`; keeps prose out of Go) and `params` with typed defaults that renderers read (ExperimentRequest has no free-form params). The loader rejects destructive actions, unknown engines, duplicate ids, and ids or resource kinds naming delete-like verbs or snapshot/backup/volume nouns. Resource kinds are provisional until WP-A/WP-B publish theirs; `ec2.subnet` is assumed for `network.blackhole_az`.

### D-L03 — Placeholders, not guesses
Drafts carry `REPLACE_ME_*` placeholders (stop alarm ARN, PromQL, FIS role, AZ, CIDR, Litmus service account and probe URL, Toxiproxy proxy name). A human fills them before anyone runs a draft. Request ids are `sha256(finding_id NUL action)[:16]`.

### D-L04 — Refinement is hypothesis-only and enforced
`draft.Refiner` returns a whole ExperimentRequest; `draft.Refine` rejects it unless every field except `hypothesis` equals the deterministic draft, and the hypothesis passes `experiments.CheckHypothesis` (one line, at most 400 characters). The orchestrator wires an LLM-backed Refiner (JobType DRAFT_EXPERIMENT) and the skill validator to it.

### D-L05 — `timmy draft` inputs until `scan` exists (M2)
`timmy draft <finding-id> --findings <file.json> --facts <file.json>`: JSON arrays of `contracts.Finding` and `contracts.Fact`. Writes `<out_dir>/experiments/<finding>-<action>.<engine>.<ext>` plus `<finding>-<action>.request.json`. Level 0 refuses (exit 1); the Referee must ALLOW before any file is written (a non-nil Referee error is a refusal); an unknown finding id is a usage error (exit 2); audit events `policy.decision` and `experiment.drafted` are recorded. Nothing is executed.

### D-L06 — FIS target selection
Targets are tag-based using the first target's tags, otherwise listed by ARN. `selectionMode` is `COUNT(max_targets)`. Kubernetes label selectors use the target's tags, else `app=<name>`.
## WP-B

### D-B1 — client-go v0.37.4
The newest k8s.io/client-go, api and apimachinery whose go.mod `go` directive is <= 1.26 (v0.38 needs Go 1.27). testcontainers-go and its k3s module are v0.45.0. Bump client-go together with the Go toolchain.

### D-B2 — Environment: context mapping beats the `env` label
`ResourceRef.Environment` is the config environment that lists the kube context; only when the context is unmapped does the object's own `env` label apply. Labels are editable by anyone with write access to the workload, so they must not downgrade a protected environment that config says a context belongs to.

### D-B3 — Context name in `ResourceRef.Account`
Kubernetes ids ("namespace/name") collide across clusters, so the kube context name is stored in `Account`. In-cluster runs have no context name and leave it empty. Fact ids hash only (resource id, key), so facts from two clusters with identical ids still collide in a FactIndex; flagged for the orchestrator.

### D-B4 — Fact vocabulary and `FactKeys`
`k8s.FactKeys` (kind -> keys, per-container keys as `containers.*.<key>`) is the contract for WP-F; a test keeps it equal to what the scout emits for the good and bad fixtures. Absent optional values are JSON null (requests/limits, tag of a digest-only image, node zone), never omitted, so checks can tell "unset" from "not collected". Images without tag and digest report tag `latest`. `placement.*` counts only non-terminal pods bound to a node. `pdb.covered` matches the PDB selector against the pod template labels in the same namespace (an empty selector covers everything, an invalid one nothing). Extras beyond the plan: `hpa.covered`, `pdb.names`, `placement.pods`, `service.selected_pods`.

### D-B5 — Errors and permission gaps
A forbidden list is audited as `scout.permission_gap` (payload scout, context, resource) and skipped; any other list/connect error is collected and returned joined while the rest is still scanned. A NotFound on Certificates means cert-manager is not installed and is silent. The first invalid fact (e.g. zero clock) stops further emission for that context to avoid a flood of identical errors.

### D-B6 — RBAC cross-check uses the fake clients' recorded actions
`docs/rbac/timmy-viewer.yaml` is compared to the (group, resource, verb) triples the scout actually issued against the client-go fakes, both ways (no ungranted call, no unused list grant). The scout only issues `list`; `get`/`watch` are granted per the plan.

### D-B7 — Integration tests tweak fixtures for a real control plane
k3s ignores status on create and runs real controllers, so the test applier skips terminal pods and gives workload templates and unbound pods an unsatisfiable nodeSelector; fixture nodes are API-only Node objects with zone labels set by the test. A minimal Certificate CRD is installed for the cert-manager case.
## WP-A

### D-A1 — Environment resolution: config mapping wins, `env` tag is the fallback
`config.EnvironmentForAWSAccount` decides a resource's environment; the `env` tag is used only when the account is unmapped. A tag must never be able to downgrade a resource in an account the operator marked protected. Tags are read from the responses that carry them inline (RDS, ASG, EC2 instances/volumes/VPCs/NAT gateways); S3, ElastiCache, ACM and Route 53 tags would each need an extra call and are not collected yet.

### D-A2 — Fact kinds and keys follow WP-C's stand-in file
Kinds: `ec2.autoscaling_group`, `ec2.nat_gateway` (not `ec2.asg`, `network.nat_gateway`); S3 uses `versioning.status` ("Enabled" | "Suspended" | "Disabled") and four `public_access_block.*` flags (bucket and `s3.account`) instead of single booleans. Extras beyond WP-C's list: `rds.db_cluster` has `read_replicas.count`; `ec2.nat_gateway` also has `vpc_id`, `availability_zone`, `state`. Other kinds: `rds.*`, `s3.bucket`, `s3.account`, `ec2.instance`, `ebs.volume`, `elasticache.replication_group`, `network.vpc`, `acm.certificate`, `route53.record`, `cloudwatch.dimension`, `iam.account`. `aws.FactKeys` is the source of truth; `test/fixtures/aws/fact_keys.json` is regenerated with `go test ./internal/scouts/aws -run FactKeysFixture -update`.

### D-A3 — A denied call omits the fact it would have produced
AccessDenied is audited as `scout.permission_gap` (service, operation, region, account, code) and collection continues. A fact whose source call was denied is omitted, never emitted as `null`/`false`, so checks cannot mistake "unknown" for "absent". Exception: S3 "not configured" error codes (NoSuchLifecycleConfiguration, etc.) are real answers and become `0`/`false`. The network collector needs VPCs, subnets and NAT gateways together, so any denied call there drops the whole network view.

### D-A4 — Global versus regional collection
Regional collectors run in every configured region. IAM, Route 53 and account-level S3 run once (in the first region) with an empty region on their ResourceRefs. Buckets are listed with the `BucketRegion` filter so each is scanned once, in its own region. Route 53 records are limited to A/AAAA/CNAME (the types that can carry health checks and traffic). CloudWatch alarms are indexed by dimension as `cloudwatch.dimension` resources (`cloudwatch:dimension/<Name>/<Value>`).

### D-A5 — IAM policy cross-check
`docs/iam/timmy-readonly-policy.json` lists exactly the actions behind the narrow interfaces; `policy_test.go` derives the expected set from the interface methods with `go/ast` and fails if an interface is added without a service-prefix entry. `sts:GetCallerIdentity` needs no permission and is excluded.

### D-A6 — Dependencies
aws-sdk-go-v2 service modules (rds, s3, s3control, autoscaling, ec2, elasticache, backup, acm, route53, cloudwatch, iam, sts) and testcontainers-go were added. The orchestrator should `go mod tidy` on merge.
## WP-G

### D-G1 — SDK module paths
The Go SDKs resolve to `github.com/anthropics/anthropic-sdk-go/v2` and `github.com/openai/openai-go/v3`. The Anthropic v2 SDK sends the API key as `Authorization: Bearer`. Both are built with `WithMaxRetries(0)`: the Runner owns retries (validate, fix, repeat) so nothing is silently re-sent and double-billed.

### D-G2 — Structured output
Anthropic: a `submit_result` tool whose input schema is the output schema, `tool_choice` auto (current models reject forced tool use), text fallback if the model answers in text. OpenAI-compatible: `response_format` json_schema (strict). Markdown fences around JSON are stripped (local models add them). Only `anthropic` and `openai`/`openrouter` prefixes are treated as tool-capable; other prefixes get skill references inlined instead of `read_skill_file`.

### D-G3 — Keys, endpoints, budget
Keys come only from `<PREFIX>_API_KEY` env vars. `llm.endpoints[prefix]` gives the base URL; `TIMMY_LLM_BASE_URL` fills in for prefixes with none (integration tests). `budget_usd_per_scan` 0 means unlimited; a call that crosses the budget completes, the next one returns `ErrBudgetExceeded` and callers fall back to deterministic output.

### D-G4 — Fixtures keyed by input hash
FakeProvider fixtures match `prompt_hash` (system + messages), then `input:<sha256 of messages>`, then `*`. Recorded scenarios use the input hash so editing a skill does not invalidate them.

### D-G5 — Omitted findings are still reported
After citation validation the ranker appends deterministic stories for findings no story mentions, so a model cannot hide a finding by omission. If nothing survives validation, the whole result is deterministic and `llm.fallback` is audited.

### D-G6 — Model choice seam
`providers.ModelChooser` (`Choose(job) (string, error)`) is satisfied by `router.Router`; M2 wires it. `StaticModel` is the simple implementation.

### D-G7 — Baselines
No-skill baselines are hand-authored FakeProvider answers representing typical failure modes (see each skill's `evals/BASELINE.md`); re-record from real models once `timmy skills eval` exists.
## WP-I

### D-I1 — One package, four renderers
`internal/render/formats` holds `md`, `html`, `json` and `sarif`; md and html share one report-card model (`buildCard`). One package keeps the model private and mutation runs once. `register.go` registers all four from `init()`; blank import in `cmd/timmy/packs.go`. `render.go` is untouched.

### D-I2 — Grade formula
`score = max(0, 100 - Σ penalty)`; penalty per finding: critical 25, high 10, medium 4, low 1. Grade: A ≥ 90, B ≥ 80, C ≥ 70, D ≥ 60, else F. One critical alone is a C; one high alone is still an A; two highs make a B. Top stories: sorted by Rank (ties by headline), first five. Findings are grouped critical→low and sorted by check id then resource id, so output is stable regardless of input order.

### D-I3 — Persona in reports
Attitude 0 (and any out-of-range attitude) emits no persona text. At 1–3 each story shows its own `Voice` if it passes `persona.Lint` (as serious text when any cited finding's check is `Serious`); otherwise the deterministic `persona.Lines.Fallback` for the story's first finding; otherwise nothing. Grudges get `Fallback(…, timesSeen)` so they escalate. Check tags and the serious flag come from `check.Lookup`; when a check is not registered there is no line rather than a guess. Every persona line is linted before inclusion; escaping is applied after.

### D-I4 — Escaping
Finding details, facts, ids and story text come from infrastructure and are data. HTML is rendered with `html/template` (context-aware escaping) plus control-character stripping; it has no scripts, links or external assets. Markdown backslash-escapes `\`*_[]<>&|#!~`, collapses newlines (so injected `# heading` or `- item` cannot start a block), and puts ids in code spans with a fence longer than any backtick run inside. Tests parse the HTML with `golang.org/x/net/html` and assert only an allow-listed set of elements and no `on*`/`href`/`src` attributes.

### D-I5 — SARIF locations need facts, which `Report` does not carry
`render.Report` has no facts, so the registry-registered SARIF renderer cannot read `tf.source`. `formats.SARIF(facts *contracts.FactIndex)` builds one that does; with it, results on Terraform resources get a `physicalLocation` (file as relative URI or `file://` for absolute paths; `region.startLine` only when the hint has an integer `line` ≥ 1; the scout currently emits none) plus a `logicalLocations` entry with the resource address. Without facts, only the logical location is emitted. Follow-up for the orchestrator: add facts (or a precomputed `Sources map[string]Location`) to `Report` so `timmy report` from memory gets locations through the registry.

### D-I6 — SARIF shape
One rule per check id (sorted), rule level and `security-severity` follow the worst finding of that check (critical 9.5, high 8.0, medium 5.5, low 3.0; levels error/error/warning/note). Rule text comes from check metadata when registered, else the finding. Check errors become `toolExecutionNotifications`; `partialFingerprints["timmy/findingId"]` carries the finding id. Output carries no tool version (determinism) and no persona text.

### D-I7 — Schema validation dependency
`github.com/santhosh-tekuri/jsonschema/v6 v6.0.3` (pure Go, supports draft-04, which the official SARIF 2.1.0 schema uses; already in the module graph as an indirect dependency) validates SARIF in unit tests. The OASIS errata01 schema is vendored at `internal/render/formats/testdata/sarif-schema-2.1.0.json`. `golang.org/x/net/html` (already indirect) is used by the HTML injection test. Both are test-only imports.

### D-I8 — WriteAll / Select
`formats.Select(formats)` resolves names via the registry (error lists available formats); `formats.WriteAll(outDir, report, renderers)` renders each in memory, then writes `report<ext>` (dir 0750, files 0600), so a failing renderer leaves no partial file. It lives in the formats package, not `render.go`. Backs `timmy report` in M2.

### D-I9 — Goldens
`go test ./internal/render/formats -update` rewrites `testdata/`; `go test -tags integration ./test/integration -run TestRenderAllFormats -update-render` rewrites `test/integration/testdata/render/`. The integration test is in-process (no `report`/`scan` command exists yet): real terraform scout facts from `plan_bad.json`, three findings, all four formats into a temp `out_dir`.
## WP-F

### D-F1 — Clock for time-based checks
`check.Func` carries no clock, so `k8s.cert.expiring` is built by `k8s.NewCertExpiring(clock)`; `init()` registers the instance with `contracts.SystemClock{}`. Tests and the integration test inject a `FixedClock`. A certificate counts as expiring when `not_after` is strictly before now+30d (expired ones included). Missing, null or unparseable `not_after` means unknown: no finding.

### D-F2 — Singleton opt-out is a label
The scout emits labels (`ResourceRef.Tags`) but no annotations, so `k8s.workload.single_replica` is silenced by the label `timmy.dev/singleton: "true"` rather than an annotation. Without it the check fires, which is the safe default. Follow-up: if an annotation is wanted, the scout needs an `annotations.*` fact.

### D-F3 — Check semantics where the spec was loose
- `no_liveness` fires only when every container's liveness fact is known and none is true. The good fixture's `exporter` sidecar has a readiness but no liveness probe and the good cluster must stay silent, so "any container" would contradict the fixtures. Tighten if the fixture gains a probe.
- `no_resources` flags a container when any of requests/limits cpu/memory is null.
- `latest_tag` flags tag `latest`. The scout already maps "no tag, no digest" to `latest` and a digest-only image to a null tag, so null means pinned and is not flagged.
- `single_node`/`single_zone` need at least 2 placed pods (one pod is `single_replica`'s business). `single_zone` also needs at least 2 distinct `node.zone` values across `v1/Node` facts, and cites those node facts as evidence. Pods on nodes without a zone label are invisible to `placement.distinct_zones`.
- `no_hpa` covers Deployments only.
- All findings carry deterministic Detail, BlastRadius and a YAML Remediation; tags come from the persona list (availability, capacity, config, scaling, certificates, kubernetes).

### D-F4 — Experiment hints and catalog kinds
All hints are valid catalog ids. `k8s.pod_kill`, `k8s.cpu_stress` and `k8s.zone_partition` accept Deployment/StatefulSet targets. `k8s.node_drain_sim` targets `v1/Node` (the Chaos Mesh renderer selects pods by node name), so a finding on a workload cannot be drafted directly against it. The catalog was left alone: widening its kinds would make the renderer emit nonsense. Follow-up for WP-L/M2: when drafting from a finding whose hint is `k8s.node_drain_sim`, resolve a node target from the workload's pods (`v1/Pod` `pod.node` facts, or the most loaded node).

### D-F5 — Resource ids collide across kinds (needs orchestrator)
Ids are `namespace/name` with no kind. A Deployment, Service and Ingress all called `api` share the id `legacy/api` in the bad fixture; `FactIndex` keeps one `ResourceRef` per id, so `ByKind("apps/v1/Deployment")` loses the Deployment once the Service's facts are added. This is very common in real clusters. It needs a contract/scout fix (include the kind in the resource id or in the index key; same family as the FactID collision already listed below). The WP-F integration test deletes the colliding Service and Ingress before scanning and says so.

### D-F6 — Integration test shape
`TestK8sChecksAgainstK3s` scans one k3s with both fixture clusters (plus `legacy/pinned`, two replicas pinned to `node-1`, and a zone label on `node-2`) in-process and runs the engine with the ten k8s checks. Good-cluster resources (`shop/*`) must produce no findings; `legacy/*` must produce exactly the expected set. k3s's own `kube-system` workloads are ignored.

## Follow-ups from WP-F

- [ ] Resource ids must include the kind (D-F5).
- [ ] Draft target resolution for `k8s.node_drain_sim` from workload findings (D-F4).
- [ ] Scout annotation facts if the singleton opt-out should be an annotation (D-F2).
- [ ] Add a liveness probe to the good fixture's exporter sidecar and tighten `no_liveness` to "any container" if desired (D-F3).
- [x] Wire `k8s.cert.expiring` to the config clock in M2 (`NewCertExpiring(deps.Clock)`) instead of the registered system-clock instance.
## WP-E

### D-E1 — "Now" comes from the Fact, not a clock
Checks have the signature `func(*FactIndex)`, so there is nowhere to inject a clock. Time-based checks (`aws.ebs.no_backup`, `aws.rds.restore_untested`) use the `CollectedAt` of the Fact they judge, which the scout stamped from its injected clock. Deterministic, no `time.Now()`, and a replayed FactIndex gives the same findings.

### D-E2 — Environment and tags come from the ResourceRef
`aws.rds.no_read_replica` fires when `ResourceRef.Environment` is `prod`/`production` (any case); the scout already resolves it from `config.EnvironmentForAWSAccount`, with the `env` tag only as fallback. `aws.rds.restore_untested` reads the `timmy:last-restore-test` tag (RFC 3339 or `YYYY-MM-DD`) from `ResourceRef.Tags`. A missing or unparseable tag counts as "no evidence of a restore"; evidence cites `backup.retention_days`.

### D-E3 — Checks whose condition needs a Fact the scout does not emit
- `aws.asg.ec2_health_only` needs "behind a load balancer". The scout emits no such Fact, so the check reads `load_balancer.attached` and skips safely while it is absent. It cannot fire until WP-A emits it (follow-up).
- `aws.route53.no_health_check` needs the routing policy. The scout emits only `health_check.attached` and `type`, so the check treats a record whose id carries a set identifier (only weighted, failover, latency and geo records have one) as a policy record. It also covers latency and geo records; follow-up: emit `routing_policy`.
- `aws.cloudwatch.no_alarm`: the scout emits `cloudwatch.dimension` Facts only for dimensions that have alarms, so "zero alarms" is the absence of a Fact. To avoid blaming a denied or empty alarm listing, the check judges only when at least one `cloudwatch.dimension` Fact exists. It cites an always-present Fact of the resource (`backup.retention_days`, `min_size`, `automatic_failover`) as evidence. Follow-up: emit `alarms.count = 0` per monitored resource so the evidence is exact.

### D-E4 — Overlap at retention 0
`aws.rds.backup_retention` (< 7 days) also fires at 0, where `aws.rds.pitr_disabled` fires too, as the plan's conditions say. Persona/ranking can fold the pair; the checks stay independent.

### D-E5 — S3 public access considers the account-level block
`aws.s3.public` treats a bucket setting as covered when the account's `s3.account` block (same account id) has the same setting on. Evidence cites the bucket Fact and, when known, the account Fact.

### D-E6 — Catalog kinds reconciled
Hints must be valid for `timmy draft` (`Catalog.NotInCatalog` is kind-aware). Changed in `internal/experiments/catalog.yaml`: `ec2.terminate_one` and `ec2.az_outage_sim` also support `ec2.autoscaling_group`; `rds.failover` also supports `rds.db_cluster`; `network.blackhole_az` also supports `network.vpc`. One WP-L assertion in `catalog_test.go` follows. Not fixed: the plan's hint `ec2.az_outage_sim` on `aws.rds.single_az` — it stops EC2 instances and has no meaning for RDS, so the catalog does not list RDS kinds for it and `timmy draft` will refuse that finding (`knownHintGaps` in `common_test.go` records it). Follow-up: pick an RDS-appropriate action for this check.

### D-E7 — Integration coverage limits (moto)
In-process: AWS scout against moto → `engine.Run` over `check.All()`. A neglected account yields the expected finding counts; a well-kept account yields none, with `aws.iam.root_no_mfa` disabled because moto never reports root MFA. Moto cannot produce `aws.acm.expiring` (no expiry date on an unvalidated certificate), `aws.iam.root_keys`, or `aws.asg.ec2_health_only` (D-E3); those three are unit-tested only. Moto's Backup `CreateBackupSelection` returns 500, so the well-kept account snapshots volumes instead of using a plan.
## M2

- **D-M2-1 Resource identity.** `ResourceRef.Key()` = sha of provider, account (kube context), kind and id; `FactID(ref, key)`, `FindingID(check, ref)`, `FactIndex.Value(ref, key)` and `ByResource(ref)` take the ref. A Service named like its Deployment, one Deployment name in two contexts, or the same Terraform address under two providers are now distinct. Region, environment and tags are descriptive and excluded. All fact and finding ids changed once; goldens regenerated (diffs verified to be ids only).

## M2-A

- **D-M2A-1 Terraform environment.** The Terraform scout sets `ResourceRef.Environment` from the `env` tag (`tags_all`, else `tags`). Unlike the AWS scout it has no account mapping to prefer, so the tag is the only source. A resource without the tag has no environment and `timmy draft` refuses it, now with a message that says to tag it. `test/demo/pipeline`'s `resolveEnvironments` stand-in is redundant and can go.
- **D-M2A-2 New AWS facts.** `load_balancer.attached` (ASG: any target group ARN or classic load balancer name), `routing_policy` (Route 53: failover, weighted, latency, geolocation, geoproximity, ip-based, multivalue, simple) and `alarms.count` on RDS instances and clusters, ASGs and ElastiCache replication groups. The scout lists CloudWatch alarms first and hands the listing to the later collectors; if the listing fails or is denied no `alarms.count` is emitted, so `aws.cloudwatch.no_alarm` stays silent (unknown, not zero). An ElastiCache group counts alarms on its own `ReplicationGroupId` dimension plus its member nodes (`CacheClusterId` values starting `<id>-`), distinct by alarm name. The `cloudwatch.dimension` facts stay (alarm names are useful in reports). No new IAM actions: `DescribeAlarms`, `DescribeAutoScalingGroups` and `ListResourceRecordSets` were already granted.
- **D-M2A-3 Terraform parity.** Terraform maps `load_balancer.attached` from `target_group_arns`/`load_balancers`. A list that is unknown until apply makes no claim of "none", but a known non-empty list still claims "attached". `alarms.count` and `route53.record` stay AWS-only: alarms are separate resources and Route 53 is not mapped. `awsOnlyKeys` in the parity test lists them and fails if one is not in the AWS list or is emitted by Terraform. The bad plan fixture's ASG now has a target group (EC2 health check behind a load balancer) and the good one too (ELB health check).
- **D-M2A-4 Checks read the facts.** `aws.asg.ec2_health_only` is unchanged (it already read `load_balancer.attached`); the moto neglected account now yields it. `aws.route53.no_health_check` judges only `routing_policy` failover or weighted (latency, geolocation and the rest are not judged), and cites the health-check and policy facts. `aws.cloudwatch.no_alarm` judges `alarms.count == 0` and cites it; the `alarmTargets` approximation and its id parsing are gone.
- **D-M2A-5 `aws.rds.single_az` has no hint.** `rds.failover` needs a Multi-AZ standby (the finding says there is none) and `ec2.az_outage_sim` only stops EC2 instances, so no catalog action fits. The hint is empty; `knownHintGaps` is gone. Revisit if the catalog gains an action that is valid on a single-AZ database.
- **D-M2A-6 Terraform remediation snippets.** For Terraform-provider findings the AWS checks keep the first paragraph and replace the snippet with an in-place edit, `# in <address>` followed by the attribute lines (`hit.terraform`). Separate-resource snippets (S3 versioning, lifecycle, public access block, read replica) reference the resource by address (`bucket = aws_s3_bucket.logs.id`, `replicate_source_db = aws_db_instance.main.identifier`). AWS findings are unchanged. A resource inside a module gets `module.x.aws_s3_bucket.logs.id`, which is not valid from outside the module; the operator adapts it.
- **D-M2A-7 Draft targets.** For a Terraform target the FIS renderer puts `REPLACE_ME_ARN_FOR_<ADDRESS>` in `resourceArns` (address upper-cased, non-alphanumerics squeezed to `_`), never selects by the plan's tags (they say nothing about what is deployed), and says so in the template description before the hypothesis so truncation cannot drop it. Kubernetes needed nothing: Terraform resources only have AWS kinds, so Chaos Mesh, Litmus and Toxiproxy never see a Terraform target.
- **D-M2A-8 Referee fails closed on environments.** New rule `known_environment`: the request's environment and every target's must be a key of config `environments`; anything else, including an empty or missing environment or no configured environments at all, is denied (`environment is not listed in config environments; unknown environments are denied`), and `allow_protected` cannot rescue it. The reason names no request text. The decision now lists 13 rules. Fixtures that run the real draft flow (`internal/experiments/draft/command_test.go`, `test/integration/experiments_draft_test.go`) now configure `staging`. Anyone using `timmy draft` must list their environments in `timmy.yaml`; `demo/run.sh` already does.

## M2-B

`timmy scan` and `timmy report` are wired end to end (`internal/scan`). Closed follow-ups are ticked above.

- **D-M2B-1 Scan pipeline.** Options and scouts are validated first (usage errors exit 2, nothing is created). The kill switch is checked again inside `Run`, before the database is opened (a grounded `Run` returns `*GroundedError`, the command prints it and exits 3). Scouts run in parallel; nothing is recorded until they have all finished, so a cancelled scan leaves no trace. Then: `StartScan`, facts, findings (with the providers that completed), check errors, stories, drafts, one `scan.completed` audit event, and the report. `scan` and `report` share one code path: both render `loadReport`, the report rebuilt from memory (`GeneratedAt` is the scan's start time), so `timmy report` writes byte-identical files without rescanning. Dismissed findings are left out; grudges are the open findings this scan saw again.
- **D-M2B-2 Scouts.** `--only` runs exactly the named scouts, enabled or not. `--plan` appends to `scouts.terraform.state_files` and turns terraform on (a usage error if `--only` leaves it out). No scouts, or terraform without files, is a usage error. A scout that fails while collecting is a warning: its facts are kept, but its provider does not count as scanned. If none completes the scan fails. `--default-env` is the environment of Terraform resources without an `env` tag, so they can be drafted; without it they are skipped with a reason.
- **D-M2B-3 Fixed findings are scoped.** `RecordFindings` takes the providers that ran; only their open findings can become fixed. A Terraform-only scan, or a scan whose AWS scout was denied, never closes an AWS finding. (Closes the WP-N follow-up.)
- **D-M2B-4 Clock-aware checks.** `check.ClockAware` plus `check.BindClock`: `k8s.cert.expiring` follows the scan clock. Every other check reads time from fact `CollectedAt`.
- **D-M2B-5 Brain.** `llm.enabled: false` or no models means deterministic stories and no audit noise. Otherwise the Thompson router picks among models qualified by the eval records `timmy skills eval` writes (`<state-dir>/skill-evals.jsonl`); `TIMMY_FAKE_LLM=1` qualifies everything and reads recorded answers from `$TIMMY_LLM_FIXTURES`. No qualified model is an `llm.fallback` audit event and deterministic stories. If the provider layer cannot be built (no API key, unreadable evals) the scan still succeeds: a warning, an `llm.unavailable` event and deterministic stories. Answers are cached in memory (`llm.cache_hit` on the second scan of the same findings). Citation validation drops invented facts (`story.dropped`); each call becomes a router outcome (valid fraction, cost from the budget, latency) through `rank.Ranker.Observe`.
- **D-M2B-6 Drafts at level 1.** For each finding with an experiment hint: `draft.For`, render, then the Referee with the real kill switch, catalog, clock and audit sink; an `Evaluate` error is a refusal. Allowed drafts are written by `draft.Write`, which audits `experiment.drafted` before leaving files (and removes the files if either step fails). Refusals and skips are audited with reasons (`draft.refused`, `draft.skipped`), and only allowed drafts appear in the report. `timmy draft` uses the same `draft.Decide` and `draft.Write`. Executors are never invoked.
- **D-M2B-7 Report.Facts.** `render.Report.Facts` (JSON `facts,omitempty`) carries the scan's facts; the registered SARIF renderer builds its index from them and emits physical locations (the Terraform plan file URI; `tf.source` still has no line).
- **D-M2B-8 Process clock.** `SOURCE_DATE_EPOCH` fixes the process clock (used for the reproducible golden reports). `--fail-on <severity>` exits 5 (`cli.ExitFindings`) when any finding is at or above it.
- **D-M2B-9 Storage location.** With the default storage URL and a non-default `--state-dir`, the database lives at `<state-dir>/timmy.db` so the kill switch and the memory sit together.
- **D-M2B-10 Persona voice.** The rank skill forbids model-written `voice`; the persona lines come from the renderer's checked fallbacks, which already lint through `persona.Lint`. There is therefore no separate voice-lint step in scan.
- **D-M2B-11 Audit volume.** One `scan.completed` event lists the finding ids instead of one event per finding (each audit append is its own transaction; this keeps a 500-resource scan around 25 ms in-process, 0.2 s as a binary).
- **D-M2B-12 Demo.** `demo/run.sh` runs the real `timmy scan` (offline: Terraform plan, `llm.enabled: false`); `test/demo/pipeline` is gone. `make demo` runs it and prints the HTML report path.

Open after M2-B:

- [ ] The persona-voice and remediation LLM jobs are not wired into scan (only ranking is); router shadow models are not run; the `skills eval` provider factory is still unwired.
- [ ] `Deps.Audit` is still a discarding sink for `timmy grounded` and standalone `timmy draft`, so those events are not in the memory audit log (scan's own events are).
- [ ] Check errors are stored through the memory cache KV (`scan/<id>/check_errors`), not in the scan record.
- [ ] `k8s.node_drain_sim` targets are still not resolved from workload findings (see D-F4 above); such drafts are skipped with a reason.
- [ ] Slack and the GitHub Action (wave 3) consume `timmy scan --format sarif|json` and `--fail-on`.

## WP-P

- **D-P1 CHECKS.md is the raw command output.** `docs/CHECKS.md` is exactly `timmy checks list --format md` with no header, so the test (`TestDocsChecksUpToDate`) is a plain byte comparison. Regenerate with `go run ./cmd/timmy checks list --format md > docs/CHECKS.md`.
- **D-P2 README config is tested.** `TestDocsReadmeConfigParses` parses the first yaml block in README.md with `config.Parse`. Keep the minimal `timmy.yaml` the first yaml block.
- **D-P3 The AWS demo seeds with the AWS CLI.** `examples/demo-aws` uses an `amazon/aws-cli` container (`seed.sh`) against moto, so there is no Go under `examples/`. `seed.sh` refuses to run unless `AWS_ENDPOINT_URL` points at moto or localhost. The scout endpoint is `http://localhost:5000`, not `127.0.0.1`, because the S3 Control API prefixes the account id to the host name and an IP address cannot take a prefix.
- **D-P4 The Kubernetes demo is not verified in CI.** There was no kind or kubectl on the build machine, so `examples/demo-k8s` is written from the check sources and says so.
- **D-P5 Docs that are not WP-P's.** README links `docs/SLACK.md` and `docs/GITHUB_ACTION.md` (written by WP-J and WP-K) with two-line sections only.

Follow-ups for the orchestrator:

- [ ] SAFETY.md known gap: the long-string-literal lint covers only `internal/experiments`; extend it to `internal/brain` and `internal/persona` (plan rule 10).
- [ ] README says the Docker image is built in CI but not published; update when WP-K's `Dockerfile` and a publish step land. Also update the "release binary" bullet when a tagged release exists.
- [ ] Run `examples/demo-k8s` once against a real kind cluster and correct the findings table if it differs.
## WP-J (Slack)

`internal/integrations/slack`, `docs/SLACK.md`. Package name `slack`; slack-go is imported as `slackapi`.

- **D-J1 Commands.** `timmy slack post` and `timmy slack serve`. `post` reads the last scan from memory (like `timmy report`), not a report file. Both refuse with a usage error when `slack.enabled` is false, `SLACK_BOT_TOKEN` is unset, or (post) `slack.channel` is empty; the root command already exits 3 while grounded.
- **D-J2 Post layout.** Summary message, then up to five top stories (lowest rank first) as thread replies, then one reply per stored draft with the approval button (value = experiment request id). Dismissed findings are left out of the counts, as in the report. The grade comes from `formats.Grade`.
- **D-J3 Tokens and the test hook.** Tokens only from `SLACK_BOT_TOKEN`, `SLACK_SIGNING_SECRET`, `SLACK_APP_TOKEN`. `TIMMY_SLACK_API_URL` overrides the Slack API base URL (tests only; documented in SLACK.md). Errors never include token values.
- **D-J4 Kill switch from Slack.** `/timmy grounded [reason]` engages the switch (actor `slack:<user id>`, reason capped at 200 runes, control characters stripped; default reason "grounded from Slack"), then audits `killswitch.engaged` to the memory audit log. The switch is engaged first (fail closed); if the audit write fails the reply says so. Already grounded: nothing is overwritten. There is no release path: `/timmy ungrounded` points at the CLI. `Handler.Switch` is an interface with `Status` and `Engage` only, so the Slack package cannot release it.
- **D-J5 Approvals.** A click on `timmy_approve` appends `experiment.approval_recorded` (request id, Slack user, channel, message ts, level) and replies in the thread with exactly "Approvals are recorded but experiments are disabled until v0.2" (no trailing period). An empty request id is an error. While grounded the click records nothing and the reply says so. No executor or Referee is called, and the package imports neither. The reply is only sent after the audit append succeeded.
- **D-J6 Who may click.** Anyone who can reach the app can ground Timmy or record an approval (grounding is the safe direction; an approval does nothing in v0.1). Restricting by Slack user or channel is a v0.2 concern when approvals start to matter.
- **D-J7 HTTP verification.** The HMAC (`v0:<ts>:<body>`, SHA-256) is checked in the package, not with slack-go's `SecretsVerifier`, because that one compares timestamps with the system clock and the plan requires the injected `Clock`. Skew limit five minutes both ways, bodies capped at 1 MiB, POST only, empty `SLACK_SIGNING_SECRET` is a usage error (never an HMAC with an empty key). Failures answer 401 with a fixed message.
- **D-J8 Socket Mode coverage.** `RunSocket` is a thin loop over `socketmode.Client` and the same `Handler`. It is tested to 100% against a fake `apps.connections.open` plus a gorilla/websocket server (hello, slash command, interactions, invalid auth, ack failures), and the integration test drives the real binary against the same kind of fake. Interactions are acknowledged before they are handled (Slack wants the ack in 3 s); slash commands are answered in the ack. A handler failure is logged to stderr and never stops the loop.
- **D-J9 Memory per request.** The handler opens the memory store for each request and closes it (the same URL rule as `timmy scan`: the default URL follows a non-default `--state-dir`). `storageURL` is copied from `internal/scan` because that one is unexported. Memory errors are never echoed to Slack (they can hold a database URL).
- **D-J10 Dependencies.** `github.com/slack-go/slack` v0.36.0; `github.com/gorilla/websocket` became a direct dependency (tests only).
- **D-J11 `slack.socket_mode` and `--listen`.** `--listen` (default `127.0.0.1:3000`) is the HTTP bind address and is ignored in Socket Mode. TLS is the reverse proxy's job.

Follow-ups for the orchestrator:

- [ ] Expose `scan.StorageURL` (or put it in `internal/config`) so `slack` stops carrying a copy.
- [ ] The scan summary has no "since last time" delta (new/seen again/fixed) because the delta is not stored with the scan.
- [ ] Optionally have `timmy scan --slack` call the same `Post` after a scan (needs a hook in `internal/scan`).
## WP-K

The GitHub Action: `timmy action` (`internal/integrations/githubaction`), `action.yml`, `Dockerfile`, `docs/GITHUB_ACTION.md`.

- **D-K1 In-process scan.** `timmy action` calls the exported `scan.Run` with the config and options built from the inputs; nothing in `internal/scan` changed. Tests inject a fake `Scan`; the integration tests run the real binary.
- **D-K2 Inputs.** Read from `INPUT_<NAME>` (upper-cased, hyphens kept, as the runner sets them for Docker actions). `terraform-plan-json` and `config` must be relative paths inside `GITHUB_WORKSPACE` (`filepath.IsLocal`), so an input cannot point the scan at `/etc` or a parent directory. `github-token` falls back to `GITHUB_TOKEN`. Bad input is a usage error (exit 2).
- **D-K3 Formats.** The configured `outputs.formats` plus `md` (the comment body) and, when `sarif` is true, `sarif`. The config's attitude and level are untouched unless the `attitude` input is set; no config means level 0.
- **D-K4 Comment.** Body = marker, a newline, the Markdown report. Over 65,536 characters it is cut on a line boundary, an odd number of code fences is closed, and a note is appended. Upsert lists the issue's comments (paging until an empty page) and updates the first one containing the marker, else creates one. Only `GET/POST /repos/{r}/issues/{n}/comments` and `PATCH /repos/{r}/issues/comments/{id}` are called. Only a comment whose author is a `Bot` (github-actions[bot] for GITHUB_TOKEN, also GitHub App tokens) and which contains the marker is Timmy's; a human pasting the marker is ignored, so nobody can make the action overwrite their comment. The PR number comes from `pull_request.number`, a top-level `number` with `pull_request`, or an `issue_comment` on a pull request.
- **D-K5 Failure policy.** No pull request (push, no event file) is a notice. GitHub refusing the comment (fork token, rate limit, network) is a `::warning::` and the run continues: failing every fork PR for a read-only token would make the action unusable there. A missing token or `GITHUB_REPOSITORY` with a pull request is a misconfiguration and fails (exit 1). `fail-on` still decides the exit code (5) after the comment, outputs and SARIF are written. A grounded Timmy exits 3, as `timmy scan`.
- **D-K6 Token hygiene.** The token is only in the Authorization header. Every error from the client has it replaced by `***`; the log and warnings are tested not to contain it. `GITHUB_API_URL` is the base URL (tests point it at `httptest`).
- **D-K7 Outputs.** `grade`, `findings`, `sarif-file` are appended to `$GITHUB_OUTPUT` as `name=value`; a value with a newline is refused so a crafted path cannot inject another output.
- **D-K8 Readable reports, state outside the workspace.** `formats.WriteAll` writes 0600 files in 0750 directories; if the container user differs from the runner's, `upload-sarif` cannot read them. The action chmods the written reports 0644 and their directory 0755 (a failure is a warning) and puts the database in `$RUNNER_TEMP/timmy`. The kill switch is still checked at `./.timmy/GROUNDED` by the root command, so a committed `GROUNDED` file grounds the action.
- **D-K9 Root image for the action (deviation from the plan's "non-root").** Tried non-root first: with the workspace mounted from a user other than uid 65532 the scan failed (`.timmy/GROUNDED: permission denied`), and what it did write was owned by 65532, unreadable by the runner. GitHub's guidance for Docker actions is to run as the default user (root). The Dockerfile therefore has two final stages: `action` (last, so the default build; distroless `static`, root) and `nonroot` (`--target nonroot`, uid 65532, for every other use). CI builds and smoke-tests both. The orchestrator may want to revisit this once an action can be tested on a real runner.
- **D-K10 Docker build check.** There is no integration test that builds the image (it takes minutes and would run in the coverage job as well); the CI `docker` job is the Docker check. It was run locally too: both images build and `timmy version` runs in them.
- **D-K11 Example workflow** is `workflow_dispatch` only, so it cannot fail CI.

Open after WP-K:

- [ ] The binary is 182 MB (stripped), so the action image is 232 MB and every run pulls it. Worth finding what is embedded or linked before a release, or publishing a prebuilt image instead of building from the Dockerfile on each run (`image: docker://...` in `action.yml`).
- [ ] The action has not run on a real GitHub runner (no way to here): the comment, `upload-sarif` and permissions are tested against a fake API only.
- [ ] Publishing the action (a tag, a registry image) is not part of WP-K.
## Open follow-ups (orchestrator)

- [x] Referee: an environment not listed in `environments` counts as unprotected. Before M3, fail closed (deny unknown environments, or require config to name every environment). (from WP-M review)
- [x] `timmy draft` (WP-L) must build `referee.Context` from the kill switch, catalog ids, clock and audit sink, and treat any `Evaluate` error as a refusal. (M2 wiring)
- [ ] Public entry point (e.g. `pkg/timmycli.Main`) so community check packs can build their own `timmy` without forking. (WP-D D-D3)
- [ ] Generate docs/CHECKS.md from `timmy checks list --format md` once WP-E/F land.
- [x] CI: bump actions/checkout and actions/setup-go to Node 24 majors (deprecation warning).

- [x] Memory: fixed-detection assumes each scan covers every provider; a partial scan (`--only terraform`) would wrongly mark other open findings fixed. Scope fixed-detection to the providers a scan ran before M2 wires `scan`. (WP-N)
- [x] `timmy draft` writes files before the `experiment.drafted` audit; an audit failure leaves an unaudited draft on disk. Consider audit-first or removing files on audit failure. (WP-L review)
- [ ] Skill eval file formats differ (WP-H, WP-L each invented one); reconcile with WP-Q's `skills eval` and register the G/H/L validators in WP-Q's registry.
- [ ] Experiment catalog resource kinds are provisional; reconcile with WP-A/WP-B kinds.
- [x] Contracts: `FactID` hashes only (resource id, key). Two kube contexts (or providers) with the same resource id and key collide in a `FactIndex`. Include provider/account/kind in the hash before M2 scans multiple clusters. (WP-B, contract change)


- [x] K8s resource ids are `namespace/name` with no kind, so a Service or Ingress named like its Deployment overwrites it in `FactIndex.ByKind` and the workload checks silently skip it. Common in real clusters; fix in the k8s scout (prefix kind) or contracts before M2 scans. (WP-F)
- [x] `render.Report` carries no facts, so the registered SARIF renderer emits only logical locations; add `Facts` (or a sources map) to the Report, or build `formats.SARIF(index)` in `timmy scan`/`report`. The terraform scout's `tf.source` has no line yet. (WP-I)
- [x] M2 wiring: register `NewCertExpiring(deps.Clock)` instead of the system-clock instance; drafts from `k8s.node_drain_sim` hints must resolve a `v1/Node` target from the workload's `pod.node` facts; render only with checks registered (persona lines read check tags via `check.Lookup`). (WP-F, WP-I)
- [x] AWS scout gaps (WP-E): emit `load_balancer.attached` on ASGs, `routing_policy` on Route 53 records, and `alarms.count` per monitored resource; until then `asg.ec2_health_only` never fires and `route53.no_health_check`/`cloudwatch.no_alarm` approximate.
- [x] `aws.rds.single_az` hints `ec2.az_outage_sim`, which doesn't apply to RDS, so `timmy draft` refuses it; pick an RDS action (e.g. `rds.failover`) or drop the hint.
- [x] Terraform scout leaves `ResourceRef.Environment` empty (no account on Terraform resources), so `timmy draft` refuses every Terraform finding. M2 scan (or the scout) should resolve it from the `env` tag like the AWS scout does; `test/demo/pipeline` does this as a stand-in. Remediation snippets also use the Terraform address as the `identifier`/`bucket` value for Terraform findings.

