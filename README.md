# Timmy

> *He wants your servers down. At least he tells you how.*

Timmy is an open source, AI-driven chaos engineering agent: a bratty ten-year-old genius loose in your server room. He scans your AWS, Kubernetes and Terraform, tells you exactly how he'd take it down (and how to stop him), and drafts controlled experiments for AWS FIS, Chaos Mesh and LitmusChaos. Timmy never runs anything without explicit permission, and v0.1 never runs anything at all.

**Status: under construction (milestone M0).** See [docs/PLAN.md](docs/PLAN.md) for the build plan and [docs/DECISIONS.md](docs/DECISIONS.md) for decisions so far.

## Safety first

- Read-only scouts, enforced by a static check in the test suite.
- No finding without evidence; LLM output is validated, never executed.
- Kill switch: `timmy grounded` stops every command until `timmy ungrounded`.
- Permission levels 0 (tattletale) and 1 (dare) only in v0.1.

## Development

Go 1.26+, Docker for integration tests.

```bash
make test               # unit tests
make test-integration   # drives the real binary
make cover              # merged coverage, gated at 100%
make mutate PKG=./internal/config
make ci
```

Licensed under Apache-2.0.
