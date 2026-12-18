package router

import (
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"sync"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// ErrNoEligibleModel means no configured, non-shadow model has qualified for
// the job. Callers fall back to deterministic output.
var ErrNoEligibleModel = errors.New("no eligible model")

// Router picks the model for each LLM job and learns from the results.
type Router interface {
	// Choose returns the model to use for job.
	Choose(job contracts.JobType) (string, error)
	// Record feeds back how a model did.
	Record(contracts.Outcome) error
	// Shadows lists the challenger models to run alongside the chosen one.
	// Their output is scored (via Record) but never used.
	Shadows() []string
}

// Posterior is the Beta(Alpha, Beta) belief about a model's reward.
type Posterior struct{ Alpha, Beta float64 }

// Mean is the expected reward, Alpha/(Alpha+Beta).
func (p Posterior) Mean() float64 { return p.Alpha / (p.Alpha + p.Beta) }

// Thompson is a Thompson-sampling Router with a Beta posterior per
// (job, model), built from the last Window outcomes. Each outcome's reward r
// in [0, 1] adds r to Alpha and 1-r to Beta on top of a uniform Beta(1,1)
// prior, so old behaviour ages out of the window and the router adapts when
// a model changes.
type Thompson struct {
	models []string
	shadow []string
	cfg    config.Router
	store  OutcomeStore
	quals  Qualifications

	mu  sync.Mutex // guards rng, which is not safe for concurrent use
	rng *rand.Rand
}

// NewThompson builds a router over models. rng supplies all randomness (seed
// it in tests); store holds the outcomes; quals gates eligibility.
func NewThompson(models []string, cfg config.Router, rng *rand.Rand, store OutcomeStore, quals Qualifications) *Thompson {
	return &Thompson{
		models: slices.Clone(models),
		shadow: slices.Clone(cfg.Shadow),
		cfg:    cfg,
		store:  store,
		quals:  quals,
		rng:    rng,
	}
}

// Record stores the outcome. Shadow and unlisted models are recorded too.
func (t *Thompson) Record(o contracts.Outcome) error {
	if err := o.Validate(); err != nil {
		return err
	}
	return t.store.Record(o)
}

// Shadows returns the configured challenger models (a copy). Shadows are not
// qualification-gated: their output is never used, so running them is safe,
// and running them is how they earn a track record.
func (t *Thompson) Shadows() []string { return slices.Clone(t.shadow) }

// Posterior returns the current belief about model for job.
func (t *Thompson) Posterior(job contracts.JobType, model string) (Posterior, error) {
	recent, err := t.store.Recent(job, model, t.cfg.Window)
	if err != nil {
		return Posterior{}, err
	}
	return posteriorOf(recent, t.cfg), nil
}

func posteriorOf(outcomes []contracts.Outcome, cfg config.Router) Posterior {
	p := Posterior{Alpha: 1, Beta: 1}
	for _, o := range outcomes {
		r := Reward(o, cfg)
		p.Alpha += r
		p.Beta += 1 - r
	}
	return p
}

// Choose returns the model to use for job.
//
// Eligible models are the configured ones that are not shadows and have
// passed the job's qualification. The leader is the eligible model with the
// highest posterior mean. With probability ExploreFloor a non-leader is
// picked uniformly (so the leader never gets more than 1-ExploreFloor of the
// traffic); otherwise one Beta draw per eligible model is taken and the
// highest draw wins.
func (t *Thompson) Choose(job contracts.JobType) (string, error) {
	if !job.Valid() {
		return "", fmt.Errorf("unknown job type %q", job)
	}
	var eligible []string
	for _, m := range t.models {
		if !slices.Contains(t.shadow, m) && t.quals.Eligible(job, m) {
			eligible = append(eligible, m)
		}
	}
	if len(eligible) == 0 {
		return "", fmt.Errorf("%w for job %q: no configured model has passed the skill's evals", ErrNoEligibleModel, job)
	}
	posts := make([]Posterior, len(eligible))
	for i, m := range eligible {
		p, err := t.Posterior(job, m)
		if err != nil {
			return "", err
		}
		posts[i] = p
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	leader := 0
	for i := range posts {
		if posts[i].Mean() > posts[leader].Mean() {
			leader = i
		}
	}
	if len(eligible) > 1 && t.rng.Float64() < t.cfg.ExploreFloor {
		pick := t.rng.Intn(len(eligible) - 1)
		if pick >= leader {
			pick++
		}
		return eligible[pick], nil
	}
	best, bestDraw := 0, -1.0
	for i, p := range posts {
		if d := beta(t.rng, p.Alpha, p.Beta); d > bestDraw {
			best, bestDraw = i, d
		}
	}
	return eligible[best], nil
}
