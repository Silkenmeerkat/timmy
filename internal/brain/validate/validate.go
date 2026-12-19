// Package validate checks LLM stories against deterministic reality: every
// cited finding and fact must exist, and every cited fact must concern a
// resource of a cited finding. Stories failing any check are dropped and the
// drop is audited, so invented citations never reach a report
// (docs/PLAN.md §2 rule 3).
package validate

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const auditActor = "timmy"

// Emitter writes audit events with an injected clock.
type Emitter struct {
	Sink  audit.Sink
	Clock contracts.Clock
}

// Emit writes one audit event.
func (e Emitter) Emit(kind string, payload map[string]any) error {
	ev, err := contracts.NewAuditEvent(e.Clock.Now(), kind, auditActor, payload)
	if err != nil {
		return err
	}
	return e.Sink.Audit(ev)
}

// Stories returns the stories of b that pass every check, ordered by their
// original rank and renumbered 1..n. Each dropped story emits a
// "story.dropped" audit event carrying the reason. b is not modified.
func Stories(b contracts.StoryBatch, findings []contracts.Finding, facts *contracts.FactIndex, em Emitter) (contracts.StoryBatch, error) {
	byID := make(map[string]contracts.Finding, len(findings))
	for _, f := range findings {
		byID[f.ID] = f
	}
	var kept []contracts.Story
	for i, s := range b.Stories {
		reason := problem(s, byID, facts)
		if reason == "" {
			kept = append(kept, s)
			continue
		}
		if err := em.Emit("story.dropped", map[string]any{
			"story_index": i, "reason": reason, "finding_ids": s.FindingIDs, "cited_fact_ids": s.CitedFactIDs,
		}); err != nil {
			return contracts.StoryBatch{}, err
		}
	}
	slices.SortStableFunc(kept, func(a, b contracts.Story) int { return cmp.Compare(a.Rank, b.Rank) })
	out := make([]contracts.Story, len(kept))
	for i, s := range kept {
		s.Rank = i + 1
		s.FindingIDs = slices.Clone(s.FindingIDs)
		s.CitedFactIDs = slices.Clone(s.CitedFactIDs)
		out[i] = s
	}
	return contracts.StoryBatch{Stories: out}, nil
}

// problem returns why s must be dropped, or "" when it is sound.
func problem(s contracts.Story, findings map[string]contracts.Finding, facts *contracts.FactIndex) string {
	if err := s.Validate(); err != nil {
		return fmt.Sprintf("invalid story: %v", err)
	}
	resources := map[string]bool{}
	for _, id := range s.FindingIDs {
		f, ok := findings[id]
		if !ok {
			return fmt.Sprintf("unknown finding id %q", id)
		}
		resources[f.Resource.Key()] = true
	}
	for _, id := range s.CitedFactIDs {
		fact, ok := facts.Get(id)
		if !ok {
			return fmt.Sprintf("unknown fact id %q", id)
		}
		if !resources[fact.Resource.Key()] {
			return fmt.Sprintf("fact %q belongs to resource %q, which none of the cited findings concern", id, fact.Resource.ID)
		}
	}
	return ""
}
