#!/usr/bin/env bash
# Timmy feature demo (end of M1 wave 2). Runs offline: no cloud credentials,
# no LLM keys, no Docker. Usage: demo/run.sh   (PAUSE=1 to step through)
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
WORK="$(mktemp -d)"
OUT="$ROOT/demo/out"
BIN="$WORK/timmy"
export GOFLAGS="${GOFLAGS:--p=2}"

step() {
  printf '\n\033[1;35m== %s ==\033[0m\n' "$1"
  if [[ "${PAUSE:-0}" == 1 ]]; then read -r -p "(enter) " _; fi
}
run() { printf '\033[2m$ %s\033[0m\n' "$*"; "$@"; }
timmy() { run "$BIN" --state-dir "$WORK/state" --config "$WORK/timmy.yaml" "$@"; }
# cfg LEVEL: staging is a normal environment, prod is protected.
cfg() {
  printf "level: %s\noutputs:\n  out_dir: %s\nenvironments:\n  staging: {}\n  prod: {protected: true}\n" "$1" "$OUT" >"$WORK/timmy.yaml"
}

step "1. Build the binary"
run go build -o "$BIN" ./cmd/timmy
cfg 1
timmy version

step "2. The check packs: 20 AWS + 10 Kubernetes checks, compiled in"
timmy checks list | sed -n 1,12p
echo "..."
"$BIN" checks list --format json | jq -r '.[].id' | awk -F. '{print $1}' | sort | uniq -c

step "3. Scout -> checks -> stories -> report (stand-in for 'timmy scan', wired in M2)"
run go run ./test/demo/pipeline -plan test/fixtures/terraform/plan_bad.json -out "$OUT" -attitude 2
run go run ./test/demo/pipeline -plan test/fixtures/terraform/plan_bad.json -out "$OUT/serious" -attitude 0 >/dev/null
echo "attitude 2 report: $OUT/report.html   attitude 0 (no persona): $OUT/serious/report.html"
sed -n 1,3p "$OUT/report.md"

step "4. Draft a chaos experiment for a finding (level 1: written, never run)"
ID="$(jq -r '[.[] | select(.check_id=="aws.asg.min_one")][0].id' "$OUT/findings.json")"
timmy draft "$ID" --findings "$OUT/findings.json" --facts "$OUT/facts.json"
ls "$OUT/experiments"

step "5. The Referee refuses at level 0"
cfg 0
timmy draft "$ID" --findings "$OUT/findings.json" --facts "$OUT/facts.json" || echo "(exit $?)"
cfg 1

step "6. Kill switch: grounded means every command refuses"
timmy grounded --reason "demo: game day cancelled"
timmy draft "$ID" --findings "$OUT/findings.json" --facts "$OUT/facts.json" || echo "(exit $?)"
timmy ungrounded

step "7. Skills: every LLM instruction lives in an Agent Skill, linted"
timmy skills lint

step "8. Model router: Thompson sampling over recorded outcomes"
timmy models stats --outcomes test/fixtures/router/outcomes.jsonl

step "Done"
echo "Reports: $OUT/report.{html,md,json,sarif}"
rm -rf "$WORK"
