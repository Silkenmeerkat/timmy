package router

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestReward(t *testing.T) {
	cfg := config.Router{CostWeight: 0.5, LatencyWeight: 0.25}
	tests := []struct {
		name string
		o    contracts.Outcome
		cfg  config.Router
		want float64
	}{
		{"success only when weights are zero", contracts.Outcome{Success: 0.8, CostUSD: 9, LatencyMS: 999999}, config.Router{}, 0.8},
		{"free and instant keeps full success", contracts.Outcome{Success: 1}, cfg, 1},
		{"half the cost scale", contracts.Outcome{Success: 1, CostUSD: CostScaleUSD / 2}, cfg, 0.75},
		{"half the latency scale", contracts.Outcome{Success: 1, LatencyMS: LatencyScaleMS / 2}, cfg, 0.875},
		{"cost and latency combine", contracts.Outcome{Success: 1, CostUSD: CostScaleUSD / 2, LatencyMS: LatencyScaleMS / 2}, cfg, 0.625},
		{"cost normalisation saturates at 1", contracts.Outcome{Success: 1, CostUSD: CostScaleUSD * 100}, cfg, 0.5},
		{"latency normalisation saturates at 1", contracts.Outcome{Success: 1, LatencyMS: LatencyScaleMS * 100}, cfg, 0.75},
		{"clipped below at 0", contracts.Outcome{Success: 0.1, CostUSD: CostScaleUSD}, config.Router{CostWeight: 5}, 0},
		{"clipped above at 1", contracts.Outcome{Success: 1}, config.Router{}, 1},
		{"exactly the cost scale", contracts.Outcome{Success: 1, CostUSD: CostScaleUSD}, cfg, 0.5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Reward(tt.o, tt.cfg); !near(got, tt.want, 1e-9) && got != tt.want {
				t.Errorf("Reward = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRewardClipsOutOfRangeSuccess(t *testing.T) {
	if got := Reward(contracts.Outcome{Success: 1.7}, config.Router{}); got != 1 {
		t.Errorf("got %v, want 1", got)
	}
	if got := Reward(contracts.Outcome{Success: -0.2}, config.Router{}); got != 0 {
		t.Errorf("got %v, want 0", got)
	}
}
