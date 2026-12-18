package router

import (
	"math"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Normalisation scales for the reward. Cost and latency are mapped linearly
// onto [0, 1] and saturate at 1, so one pathological call cannot dominate.
const (
	// CostScaleUSD is the per-call cost that counts as "fully expensive".
	// A scan makes many small calls; five cents for one call is already
	// far above a typical bill for the jobs Timmy does.
	CostScaleUSD = 0.05
	// LatencyScaleMS is the per-call latency that counts as "fully slow".
	// Thirty seconds is about where a human stops waiting on a CLI.
	LatencyScaleMS = 30000
)

// Reward turns an outcome into a value in [0, 1]:
//
//	clip(success - cost_weight*min(1, cost/CostScaleUSD)
//	             - latency_weight*min(1, latency/LatencyScaleMS), 0, 1)
//
// With both weights at zero (the default) the reward is just the success
// score, so cost and speed only matter once the operator opts in.
func Reward(o contracts.Outcome, cfg config.Router) float64 {
	cost := math.Min(1, o.CostUSD/CostScaleUSD)
	latency := math.Min(1, float64(o.LatencyMS)/LatencyScaleMS)
	r := o.Success - cfg.CostWeight*cost - cfg.LatencyWeight*latency
	return math.Max(0, math.Min(1, r))
}
