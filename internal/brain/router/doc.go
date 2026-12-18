// Package router chooses which model runs each LLM job and learns from how
// the models do.
//
// Thompson is the router: per (job, model) it keeps a Beta posterior over the
// last Window outcomes' rewards, qualifies models through the skill evals,
// keeps shadow models out of production and guarantees an exploration floor.
// The scorers turn one call into an Outcome.Success value.
//
// # Eval-results JSONL (qualification gate)
//
// Until WP-Q's `timmy skills eval` writes results, the gate reads JSONL, one
// EvalResult per line (blank lines ignored, unknown fields rejected):
//
//	{"skill":"draft-experiment","job":"draft_experiment","model":"ollama/qwen3-coder","passed":8,"total":10}
//
// A model is eligible for a job when passed/total >= MinPassRate on the
// latest line for that (job, model). See test/fixtures/router/eval_results.jsonl.
//
// # Outcomes JSONL (models stats)
//
// `timmy models stats --outcomes file.jsonl` reads one contracts.Outcome per
// line:
//
//	{"job":"persona_voice","model":"openai/tiny","success":0.4,"cost_usd":0.001,"latency_ms":900}
//
// This flag stands in for the database until M2. See
// test/fixtures/router/outcomes.jsonl.
package router
