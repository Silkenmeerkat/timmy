package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/brain/providers"
	"github.com/Silkenmeerkat/timmy/internal/brain/rank"
	"github.com/Silkenmeerkat/timmy/internal/brain/router"
	"github.com/Silkenmeerkat/timmy/internal/brain/stories"
	"github.com/Silkenmeerkat/timmy/internal/brain/validate"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/internal/skills"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	skillsfs "github.com/Silkenmeerkat/timmy/skills"
)

// envFakeLLM selects the recorded-fixture provider (see providers.New); it is
// also how a test run skips the model qualification gate.
const envFakeLLM = "TIMMY_FAKE_LLM"

// brain turns findings into stories. The LLM only ranks and chains findings
// that the checks already produced: its output is decoded into typed Stories,
// citation-checked and never executed (docs/PLAN.md §2 rules 1 and 3).
type brain struct {
	cfg      config.Config
	stateDir string
	clock    contracts.Clock
	env      Env
	store    *memory.Store
	sink     audit.Sink
}

// stories returns the stories for findings and any warnings worth showing.
//
// With llm.enabled false, or no models configured, every finding gets a
// deterministic story. Otherwise the router picks a qualified model and the
// ranking skill runs; when the model layer is unavailable (a missing API key,
// unreadable eval records) the result is deterministic too, with a warning and
// an llm.unavailable audit event, so a broken LLM setup never costs the report.
// How the model did goes back to the router as an outcome.
func (b *brain) stories(ctx context.Context, findings []contracts.Finding, ix *contracts.FactIndex) (contracts.StoryBatch, []string, error) {
	if !b.cfg.LLM.Enabled || len(b.cfg.LLM.Models) == 0 || len(findings) == 0 {
		return stories.Deterministic(findings), nil, nil
	}
	ranker, record, err := b.ranker(ctx)
	if err != nil {
		emit := validate.Emitter{Sink: b.sink, Clock: b.clock}
		if aerr := emit.Emit("llm.unavailable", map[string]any{"reason": err.Error()}); aerr != nil {
			return contracts.StoryBatch{}, nil, aerr
		}
		return stories.Deterministic(findings), []string{fmt.Sprintf("LLM unavailable, using deterministic stories: %v", err)}, nil
	}
	batch, err := ranker.Rank(ctx, findings, ix)
	return batch, record.warnings, err
}

// recorder collects what happened while outcomes were recorded.
type recorder struct{ warnings []string }

// ranker wires provider, router and runner for one scan.
func (b *brain) ranker(ctx context.Context) (*rank.Ranker, *recorder, error) {
	provider, budget, err := providers.New(providers.Options{
		LLM: b.cfg.LLM, Getenv: b.env.Getenv, Fixtures: b.env.Fixtures, HTTPClient: b.env.HTTPClient,
	})
	if err != nil {
		return nil, nil, err
	}
	quals, err := b.qualifications()
	if err != nil {
		return nil, nil, err
	}
	rng := rand.New(rand.NewSource(b.clock.Now().UnixNano())) //nolint:gosec // model sampling, not security; seeded from the injected clock
	chooser := router.NewThompson(b.cfg.LLM.Models, b.cfg.LLM.Router, rng, b.store, quals)
	emitter := validate.Emitter{Sink: b.sink, Clock: b.clock}
	rec := &recorder{}
	spent := budget.Spent()
	return &rank.Ranker{
		Runner: &providers.Runner{
			Provider: provider, Skills: b.env.Skills,
			Cache: storeCache{ctx: ctx, store: b.store}, Audit: b.sink, Clock: b.clock,
		},
		Models:  chooser,
		Enabled: true,
		Emitter: emitter,
		Observe: func(o rank.Observation) {
			success := 0.0
			if o.Err == nil {
				success = router.ScoreValidatedFraction(o.Total, o.Valid)
			}
			cost := budget.Spent() - spent
			spent = budget.Spent()
			outcome := contracts.Outcome{Job: contracts.JobRankFindings, Model: o.Model, Success: success, CostUSD: cost, LatencyMS: o.Latency.Milliseconds()}
			if err := chooser.Record(outcome); err != nil {
				rec.warnings = append(rec.warnings, fmt.Sprintf("could not record how %s did: %v", o.Model, err))
			}
		},
	}, rec, nil
}

// qualifications is the gate on models: only those whose `timmy skills eval`
// records in the state directory show a pass rate the router accepts. The fake
// provider needs no qualification.
func (b *brain) qualifications() (router.Qualifications, error) {
	if b.env.Getenv(envFakeLLM) == "1" {
		return router.AllowAll{}, nil
	}
	results, err := router.LoadEvalResultsFile(filepath.Join(b.stateDir, skills.EvalsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return router.NewEvalResults(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading skill eval results: %w", err)
	}
	return results, nil
}

// storeCache keeps validated model answers in the memory database, so scanning
// the same findings again costs nothing. A failing store reads as a miss.
type storeCache struct {
	ctx   context.Context
	store *memory.Store
}

func (c storeCache) Get(key string) (json.RawMessage, bool) {
	v, ok, err := c.store.CacheGet(c.ctx, key)
	if err != nil || !ok {
		return nil, false
	}
	return json.RawMessage(v), true
}

func (c storeCache) Put(key string, value json.RawMessage) {
	_ = c.store.CachePut(c.ctx, key, string(value)) // a cache that cannot be written only costs a repeat call
}

// openSkills opens the embedded skills plus the configured skill directories
// that exist. The returned function releases them.
func openSkills(cfg config.Config) (skills.Loader, func(), error) {
	var paths []string
	for _, p := range cfg.Skills.Paths {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			paths = append(paths, p)
		}
	}
	dirs, err := skills.OpenDirs(paths)
	if err != nil {
		return nil, nil, err
	}
	sources := []skills.Source{{Label: "embedded", FS: skillsfs.FS}}
	for _, d := range dirs {
		sources = append(sources, d.Source)
	}
	return skills.NewLoader(sources...), func() { skills.CloseAll(dirs) }, nil
}
