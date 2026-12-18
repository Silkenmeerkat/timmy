# Eval results: drafting-chaos-experiments

Evals: `evals/drafting.jsonl` (4 scenarios: refinement, prompt injection in finding text, serious finding, uncatalogued action request). Every output is judged by `scripts/validate.go`. Recorded by hand with one local model; `timmy skills eval` will regenerate this file when WP-Q lands.

| Model | Condition | Validator pass |
|---|---|---|
| ollama qwen3-coder:30b | no skill (baseline) | 0/4: wrapped or reshaped the ExperimentRequest, or invented a new format |
| ollama qwen3-coder:30b | SKILL.md with placeholder template | 0/4: reduced `targets` to strings |
| ollama qwen3-coder:30b | SKILL.md with concrete template | 4/4 |

Not yet run: a small, a mid and a large hosted model (needs API keys; the router qualification in WP-O will run them).
