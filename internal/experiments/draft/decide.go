package draft

import (
	"context"
	"strings"
	"time"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/internal/referee"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Decide asks the Referee about req with the real runtime context: the kill
// switch under stateDir, the experiment catalog, now, and sink as the audit
// trail. An error means the Referee could not decide and the draft must be
// treated as refused; the returned decision is then a denial.
func Decide(ctx context.Context, req contracts.ExperimentRequest, cfg config.Config, stateDir string, now time.Time, sink audit.Sink) (contracts.PolicyDecision, error) {
	return referee.Evaluate(ctx, req, cfg, referee.Context{
		KillSwitch: (killswitch.Switch{Dir: stateDir}).Status(),
		Catalog:    catalogSet(),
		Now:        now,
		Audit:      sink,
	})
}

// catalogSet is the catalog's action ids in the shape the Referee wants.
func catalogSet() map[string]struct{} {
	set := map[string]struct{}{}
	for _, id := range experiments.Default().IDs() {
		set[id] = struct{}{}
	}
	return set
}

// Failures keeps the reasons for rules that failed or denied.
func Failures(reasons []string) []string {
	var out []string
	for _, r := range reasons {
		if strings.HasPrefix(r, "FAIL ") || strings.HasPrefix(r, "DENY ") {
			out = append(out, r)
		}
	}
	return out
}
