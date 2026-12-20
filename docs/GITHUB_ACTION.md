# Timmy as a GitHub Action

Timmy scans the Terraform plan your pull request produces, comments the report on the pull request, writes a SARIF file for code scanning and can fail the check. It only reads: it never changes code, branches or checks, and it never runs an experiment. The only GitHub API calls it makes are to the pull request's issue comments.

## Use it

```yaml
- run: terraform show -json tfplan > plan.json
- id: timmy
  uses: Silkenmeerkat/timmy@v0   # pin a tag or a commit
  with:
    terraform-plan-json: plan.json
    attitude: "1"
    fail-on: high
- uses: github/codeql-action/upload-sarif@v3
  if: ${{ !cancelled() }}
  with:
    sarif_file: ${{ steps.timmy.outputs.sarif-file }}
```

The job needs `pull-requests: write` for the comment and `security-events: write` for `upload-sarif`. A complete workflow is in `.github/workflows/timmy-example.yml` (manual trigger only, so it is inert in this repository).

## Inputs

| Input | Default | Meaning |
|---|---|---|
| `terraform-plan-json` | required | Plan JSON from `terraform show -json`, relative to the workspace. Several paths: comma or newline separated. |
| `config` | `timmy.yaml` if present | Path of the Timmy config, relative to the workspace. Without a file Timmy's defaults apply: **level 0**, so the action never drafts experiments. Only a config that says `level: 1` makes it draft files. Executors are stubs either way. |
| `attitude` | the configured one | 0 report card, 1 smirk, 2 brat, 3 tantrum. |
| `fail-on` | never fails | `low`, `medium`, `high` or `critical`. A finding at or above it makes the step exit with code 5, after the comment and outputs are written. |
| `comment` | `true` | Post the report as a pull request comment. |
| `sarif` | `true` | Write `report.sarif`. |
| `github-token` | `${{ github.token }}` | Used only for the comment. Never logged. |

## Outputs

`grade` (letter grade), `findings` (count) and `sarif-file` (path relative to the workspace, empty when `sarif` is `false`).

## The comment

The comment starts with the hidden marker `<!-- timmy-report -->`. On every run Timmy looks for a comment with the marker and updates it, so a pull request has one Timmy comment, not one per push. Only a comment written by a bot (`user.type` is `Bot`, as for `GITHUB_TOKEN`) counts: a person pasting the marker is ignored. A report too long for one comment (65,536 characters) is cut on a line boundary with a note saying so; the full report is in the files of the run.

No comment is posted, and the run does not fail, when:

- the event is not a pull request (a `push`, say): a notice says so;
- `comment` is `false`;
- GitHub refuses the comment, as it does for pull requests from forks, whose token is read-only: a warning says so.

## Files and state

Reports go to the config's `outputs.out_dir` (default `./timmy-report`) and are made world-readable, because the container may run as another user than the runner and the runner has to read `report.sarif`. Timmy's database goes to `$RUNNER_TEMP/timmy`, not into your checkout.

## Image

The `Dockerfile` builds a static binary (`CGO_ENABLED=0`) on distroless. The action stage (the default) runs as root, as GitHub recommends for Docker actions, because a non-root user cannot write into the workspace the runner mounts. `docker build --target nonroot .` gives the same binary as uid 65532 for everywhere else. CI builds both without publishing them.

Docker actions only run on Linux runners.
