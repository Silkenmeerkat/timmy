package scan

import (
	"context"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/internal/experiments/draft"
	"github.com/Silkenmeerkat/timmy/internal/experiments/renderers"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// drafter turns findings with experiment hints into drafts at level 1. A draft
// is a file for a human to read: nothing here, and nothing anywhere in v0.1,
// executes an experiment. Only the Referee can allow a draft to be written.
type drafter struct {
	cfg      config.Config
	stateDir string
	actor    string
	clock    contracts.Clock
	sink     audit.Sink
}

// drafted is what drafting produced.
type drafted struct {
	drafts  []contracts.ExperimentDraft // approved and written
	refused int                         // the Referee said no (or could not decide)
	skipped int                         // no draft could be made for the finding
}

// draft drafts every finding that carries an experiment hint. Below level 1 it
// does nothing at all. Each draft is judged by the Referee with the real kill
// switch, catalog and clock; an Evaluate error counts as a refusal. Skips and
// refusals are audited with their reason, approved drafts are written together
// with their experiment.drafted event, and an audit or write failure fails the
// scan: no decision goes unrecorded.
func (d *drafter) draft(ctx context.Context, findings []contracts.Finding, ix *contracts.FactIndex) (drafted, error) {
	var out drafted
	if d.cfg.Level < contracts.LevelDare {
		return out, nil
	}
	for _, f := range findings {
		if f.ExperimentHint == "" {
			continue
		}
		req, rendered, err := d.prepare(f, ix)
		if err != nil {
			out.skipped++
			if aerr := d.record("draft.skipped", map[string]any{"finding_id": f.ID, "reason": err.Error()}); aerr != nil {
				return out, aerr
			}
			continue
		}
		decision, err := draft.Decide(ctx, req, d.cfg, d.stateDir, d.clock.Now(), d.sink)
		if err != nil || !decision.Allowed {
			out.refused++
			reasons := draft.Failures(decision.Reasons)
			if err != nil {
				reasons = append(reasons, "the Referee could not decide: "+err.Error())
			}
			if aerr := d.record("draft.refused", map[string]any{"finding_id": f.ID, "request_id": req.ID, "reasons": reasons}); aerr != nil {
				return out, aerr
			}
			continue
		}
		if _, err := draft.Write(d.sink, d.actor, d.clock.Now(), d.cfg.Outputs.OutDir, rendered); err != nil {
			return out, err
		}
		out.drafts = append(out.drafts, rendered)
	}
	return out, nil
}

// prepare builds the request for f and renders it.
func (d *drafter) prepare(f contracts.Finding, ix *contracts.FactIndex) (contracts.ExperimentRequest, contracts.ExperimentDraft, error) {
	req, err := draft.For(f, ix, d.cfg)
	if err != nil {
		return req, contracts.ExperimentDraft{}, err
	}
	rendered, err := renderers.Render(experiments.Default(), req)
	return req, rendered, err
}

func (d *drafter) record(kind string, payload map[string]any) error {
	ev, _ := contracts.NewAuditEvent(d.clock.Now(), kind, d.actor, payload) // kind and payload are ours; a blank actor is refused by the sink
	return d.sink.Audit(ev)
}
