package executors

import (
	"context"
	"errors"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestEveryExecutorRefusesToRun(t *testing.T) {
	approved := contracts.PolicyDecision{RequestID: "x", Allowed: true, Level: contracts.LevelDare, Reasons: []string{"draft only"}}
	for _, e := range []contracts.Engine{contracts.EngineAWSFIS, contracts.EngineChaosMesh, contracts.EngineLitmus, contracts.EngineToxiproxy} {
		x := For(e)
		if x.Engine() != e {
			t.Errorf("For(%s).Engine() = %s", e, x.Engine())
		}
		// Even an allowed decision must not run anything in v0.1.
		if err := x.Run(context.Background(), contracts.ExperimentDraft{}, approved); !errors.Is(err, ErrExecutionDisabled) {
			t.Errorf("%s: Run returned %v, want ErrExecutionDisabled", e, err)
		}
	}
}
