package stories

import (
	"context"
	"fmt"

	"github.com/Silkenmeerkat/timmy/internal/brain/providers"
	"github.com/Silkenmeerkat/timmy/internal/brain/validate"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// FormatText marks a Remediation that is prose only (the deterministic
// fallback); LLM remediations use the formats the writing-remediations skill
// defines.
const FormatText = "text"

// Remediation is an LLM-proposed fix for one Finding. It is text for a human
// to review; nothing ever applies it (docs/PLAN.md §2 rule 1).
type Remediation struct {
	FindingID   string `json:"finding_id"`
	Format      string `json:"format"`
	Snippet     string `json:"snippet"`
	Explanation string `json:"explanation"`
}

// Remediator asks the writing-remediations skill for fixes.
type Remediator struct {
	Runner  *providers.Runner
	Models  providers.ModelChooser
	Enabled bool // llm.enabled
	Emitter validate.Emitter
}

// Remediate returns the model's validated remediation for f, or, whenever the
// LLM path is off or fails for any reason, the finding's own deterministic
// remediation text. The error is non-nil only if the fallback cannot be audited.
func (r *Remediator) Remediate(ctx context.Context, f contracts.Finding, facts *contracts.FactIndex) (Remediation, error) {
	fallback := Remediation{FindingID: f.ID, Format: FormatText, Explanation: f.Remediation}
	if !r.Enabled {
		return fallback, nil
	}
	model, err := r.Models.Choose(contracts.JobRemediation)
	if err == nil {
		var out Remediation
		out, err = providers.Run(ctx, r.Runner, providers.Job{
			Type: contracts.JobRemediation, Model: model,
			Data: []providers.NamedData{{Label: "finding", Value: f}, {Label: "facts", Value: facts.ByResource(f.Resource.ID)}},
		}, func(o Remediation) []string {
			if o.FindingID != f.ID {
				return []string{fmt.Sprintf("finding_id must be %q, got %q", f.ID, o.FindingID)}
			}
			return nil
		})
		if err == nil {
			return out, nil
		}
	}
	return fallback, r.Emitter.Emit("llm.fallback", map[string]any{"job": string(contracts.JobRemediation), "reason": err.Error()})
}
