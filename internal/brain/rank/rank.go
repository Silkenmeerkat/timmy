// Package rank turns Findings and their Facts into the ordered, chained
// StoryBatch a report shows, using the ranking-resilience-findings skill.
package rank

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/Silkenmeerkat/timmy/internal/brain/providers"
	"github.com/Silkenmeerkat/timmy/internal/brain/stories"
	"github.com/Silkenmeerkat/timmy/internal/brain/validate"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Ranker ranks findings.
type Ranker struct {
	Runner  *providers.Runner
	Models  providers.ModelChooser // router.Router satisfies this
	Enabled bool                   // llm.enabled
	Emitter validate.Emitter
}

// Rank returns the stories for findings. With the LLM enabled the model ranks
// and chains them; its stories are citation-checked (invented ones are dropped
// and audited) and findings it omitted get deterministic stories, so nothing is
// hidden. If the LLM is disabled, over budget, unavailable, or produces nothing
// valid, the result is one deterministic story per finding by severity. The
// error is non-nil only when an audit event cannot be written.
func (r *Ranker) Rank(ctx context.Context, findings []contracts.Finding, facts *contracts.FactIndex) (contracts.StoryBatch, error) {
	if !r.Enabled || len(findings) == 0 {
		return stories.Deterministic(findings), nil
	}
	batch, err := r.ask(ctx, findings, facts)
	if err == nil {
		return stories.Complete(batch, findings), nil
	}
	return stories.Deterministic(findings), r.Emitter.Emit("llm.fallback", map[string]any{"job": string(contracts.JobRankFindings), "reason": err.Error()})
}

func (r *Ranker) ask(ctx context.Context, findings []contracts.Finding, facts *contracts.FactIndex) (contracts.StoryBatch, error) {
	model, err := r.Models.Choose(contracts.JobRankFindings)
	if err != nil {
		return contracts.StoryBatch{}, err
	}
	batch, err := providers.Run(ctx, r.Runner, providers.Job{
		Type: contracts.JobRankFindings, Model: model,
		Data: []providers.NamedData{{Label: "findings", Value: findings}, {Label: "facts", Value: factsOf(findings, facts)}},
	}, (func(contracts.StoryBatch) []string)(nil))
	if err != nil {
		return contracts.StoryBatch{}, err
	}
	kept, err := validate.Stories(batch, findings, facts, r.Emitter)
	if err != nil {
		return contracts.StoryBatch{}, err
	}
	if len(kept.Stories) == 0 {
		return contracts.StoryBatch{}, errNoValidStory
	}
	return kept, nil
}

// factsOf returns the facts about the resources the findings concern.
func factsOf(findings []contracts.Finding, ix *contracts.FactIndex) []contracts.Fact {
	seen := map[string]bool{}
	var out []contracts.Fact
	for _, f := range findings {
		if seen[f.Resource.ID] {
			continue
		}
		seen[f.Resource.ID] = true
		out = append(out, ix.ByResource(f.Resource.ID)...)
	}
	slices.SortFunc(out, func(a, b contracts.Fact) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

var errNoValidStory = errors.New("no story survived citation validation")
