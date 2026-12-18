package router

import (
	"errors"
	"math/rand"
	"slices"
	"sync"
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const job = contracts.JobPersonaVoice

// sim drives a router against fake models whose true success rates are known.
type sim struct {
	t     *testing.T
	r     *Thompson
	truth map[string]float64
	env   *rand.Rand // the environment's coin, independent of the router's rng
}

func newSim(t *testing.T, seed int64, cfg config.Router, truth map[string]float64) *sim {
	t.Helper()
	models := make([]string, 0, len(truth))
	for m := range truth {
		models = append(models, m)
	}
	slices.Sort(models)
	r := NewThompson(models, cfg, newRNG(seed), NewMemoryStore(), AllowAll{})
	return &sim{t: t, r: r, truth: truth, env: newRNG(seed + 1000)}
}

// round makes one choice, plays it and records the result; returns the choice.
func (s *sim) round() string {
	s.t.Helper()
	m, err := s.r.Choose(job)
	if err != nil {
		s.t.Fatal(err)
	}
	success := 0.0
	if s.env.Float64() < s.truth[m] {
		success = 1
	}
	if err := s.r.Record(contracts.Outcome{Job: job, Model: m, Success: success}); err != nil {
		s.t.Fatal(err)
	}
	return m
}

func (s *sim) share(rounds int, model string) float64 {
	s.t.Helper()
	hits := 0
	for i := 0; i < rounds; i++ {
		if s.round() == model {
			hits++
		}
	}
	return float64(hits) / float64(rounds)
}

func routerCfg(window int, floor float64) config.Router {
	return config.Router{Strategy: "thompson", Window: window, ExploreFloor: floor}
}

func TestBestModelIsChosenMostOften(t *testing.T) {
	truth := map[string]float64{"good": 0.9, "ok": 0.6, "bad": 0.3}
	for seed := int64(1); seed <= 10; seed++ {
		s := newSim(t, seed, routerCfg(300, 0.05), truth)
		if got := s.share(500, "good"); got <= 0.8 {
			t.Errorf("seed %d: best model chosen %.0f%% of 500 rounds, want > 80%%", seed, got*100)
		}
	}
}

func TestRouterAdaptsWhenTrueRatesSwap(t *testing.T) {
	const window = 40
	s := newSim(t, 3, routerCfg(window, 0.1), map[string]float64{"a": 0.9, "b": 0.6, "c": 0.3})
	if got := s.share(300, "a"); got < 0.7 {
		t.Fatalf("before the swap a was chosen only %.0f%%", got*100)
	}
	s.truth = map[string]float64{"a": 0.3, "b": 0.6, "c": 0.9}
	s.share(10*window, "c") // let the window turn over several times
	if got := s.share(200, "c"); got < 0.6 {
		t.Errorf("after the swap c (now best) was chosen %.0f%% of the last 200 rounds, want >= 60%%", got*100)
	}
	if got := s.share(200, "a"); got > 0.15 {
		t.Errorf("after the swap a (now worst) is still chosen %.0f%% of the time", got*100)
	}
}

func TestChooseSkipsModelsThatFailedQualification(t *testing.T) {
	q := NewEvalResults()
	_ = q.Add(EvalResult{Skill: "s", Job: job, Model: "qualified", Passed: 5, Total: 5})
	_ = q.Add(EvalResult{Skill: "s", Job: job, Model: "failed", Passed: 1, Total: 5})
	r := NewThompson([]string{"failed", "qualified", "untested"}, routerCfg(50, 0.5), newRNG(1), NewMemoryStore(), q)
	for i := 0; i < 200; i++ {
		m, err := r.Choose(job)
		if err != nil || m != "qualified" {
			t.Fatalf("Choose = %q, %v; only the qualified model may be chosen", m, err)
		}
	}
}

func TestQualificationIsPerJob(t *testing.T) {
	q := NewEvalResults()
	_ = q.Add(EvalResult{Skill: "s", Job: contracts.JobRemediation, Model: "m", Passed: 5, Total: 5})
	r := NewThompson([]string{"m"}, routerCfg(50, 0), newRNG(1), NewMemoryStore(), q)
	if _, err := r.Choose(contracts.JobRemediation); err != nil {
		t.Errorf("remediation: %v", err)
	}
	if _, err := r.Choose(contracts.JobPersonaVoice); !errors.Is(err, ErrNoEligibleModel) {
		t.Errorf("persona_voice: err = %v, want ErrNoEligibleModel", err)
	}
}

func TestChooseWithNoEligibleModelIsAClearError(t *testing.T) {
	r := NewThompson([]string{"m"}, routerCfg(50, 0), newRNG(1), NewMemoryStore(), NewEvalResults())
	m, err := r.Choose(job)
	if !errors.Is(err, ErrNoEligibleModel) || m != "" {
		t.Fatalf("Choose = %q, %v; want ErrNoEligibleModel", m, err)
	}
	if want := `no eligible model for job "persona_voice"`; err.Error()[:len(want)] != want {
		t.Errorf("error %q should start with %q", err, want)
	}
	empty := NewThompson(nil, routerCfg(50, 0), newRNG(1), NewMemoryStore(), AllowAll{})
	if _, err := empty.Choose(job); !errors.Is(err, ErrNoEligibleModel) {
		t.Errorf("no models configured: err = %v", err)
	}
}

func TestChooseRejectsUnknownJob(t *testing.T) {
	r := NewThompson([]string{"m"}, routerCfg(50, 0), newRNG(1), NewMemoryStore(), AllowAll{})
	if _, err := r.Choose("bogus"); err == nil {
		t.Fatal("want an error for an unknown job type")
	}
}

func TestSingleEligibleModelIsAlwaysChosenEvenWithFullExploration(t *testing.T) {
	r := NewThompson([]string{"only"}, routerCfg(50, 1), newRNG(1), NewMemoryStore(), AllowAll{})
	for i := 0; i < 50; i++ {
		if m, err := r.Choose(job); err != nil || m != "only" {
			t.Fatalf("Choose = %q, %v", m, err)
		}
	}
}

func TestShadowModelsAreNeverReturned(t *testing.T) {
	cfg := routerCfg(100, 0.3)
	cfg.Shadow = []string{"challenger"}
	store := NewMemoryStore()
	// The challenger has a spotless record and the incumbent a poor one, so
	// only the shadow rule keeps it out.
	for i := 0; i < 50; i++ {
		_ = store.Record(contracts.Outcome{Job: job, Model: "challenger", Success: 1})
		_ = store.Record(contracts.Outcome{Job: job, Model: "incumbent", Success: 0.2})
		_ = store.Record(contracts.Outcome{Job: job, Model: "other", Success: 0.1})
	}
	r := NewThompson([]string{"incumbent", "challenger", "other"}, cfg, newRNG(5), store, AllowAll{})
	seen := map[string]int{}
	for i := 0; i < 2000; i++ {
		m, err := r.Choose(job)
		if err != nil {
			t.Fatal(err)
		}
		seen[m]++
	}
	if seen["challenger"] != 0 {
		t.Errorf("shadow model returned %d times", seen["challenger"])
	}
	if seen["incumbent"] == 0 || seen["other"] == 0 {
		t.Errorf("real models should still be chosen: %v", seen)
	}
}

func TestOnlyShadowModelsMeansNoEligibleModel(t *testing.T) {
	cfg := routerCfg(100, 0.3)
	cfg.Shadow = []string{"m"}
	r := NewThompson([]string{"m"}, cfg, newRNG(1), NewMemoryStore(), AllowAll{})
	if _, err := r.Choose(job); !errors.Is(err, ErrNoEligibleModel) {
		t.Fatalf("err = %v, want ErrNoEligibleModel", err)
	}
}

func TestShadowsExposesTheConfiguredChallengers(t *testing.T) {
	cfg := routerCfg(100, 0.3)
	cfg.Shadow = []string{"x", "y"}
	r := NewThompson([]string{"a"}, cfg, newRNG(1), NewMemoryStore(), AllowAll{})
	got := r.Shadows()
	if !slices.Equal(got, []string{"x", "y"}) {
		t.Fatalf("Shadows = %v", got)
	}
	got[0] = "mutated"
	if r.Shadows()[0] != "x" {
		t.Error("Shadows must return a copy")
	}
	if got := NewThompson(nil, routerCfg(1, 0), newRNG(1), NewMemoryStore(), AllowAll{}).Shadows(); len(got) != 0 {
		t.Errorf("no shadows configured but got %v", got)
	}
}

func TestShadowOutcomesAreRecordedAndScored(t *testing.T) {
	cfg := routerCfg(100, 0)
	cfg.Shadow = []string{"challenger"}
	r := NewThompson([]string{"a"}, cfg, newRNG(1), NewMemoryStore(), AllowAll{})
	if err := r.Record(contracts.Outcome{Job: job, Model: "challenger", Success: 1}); err != nil {
		t.Fatal(err)
	}
	p, err := r.Posterior(job, "challenger")
	if err != nil || p.Alpha != 2 || p.Beta != 1 {
		t.Fatalf("posterior = %+v, %v; want Beta(2,1)", p, err)
	}
}

func TestExploreFloorIsHonouredStatistically(t *testing.T) {
	const draws = 5000
	for _, floor := range []float64{0, 0.1, 0.3} {
		store := NewMemoryStore()
		for i := 0; i < 300; i++ { // a runaway leader and two clear losers
			_ = store.Record(contracts.Outcome{Job: job, Model: "leader", Success: 1})
			_ = store.Record(contracts.Outcome{Job: job, Model: "x", Success: 0})
			_ = store.Record(contracts.Outcome{Job: job, Model: "y", Success: 0})
		}
		r := NewThompson([]string{"leader", "x", "y"}, routerCfg(300, floor), newRNG(11), store, AllowAll{})
		other := 0
		for i := 0; i < draws; i++ {
			m, _ := r.Choose(job)
			if m != "leader" {
				other++
			}
		}
		got := float64(other) / draws
		if got < floor-0.02 || got > floor+0.02 {
			t.Errorf("floor %.2f: non-leader share = %.3f", floor, got)
		}
	}
}

func TestExplorationSpreadsAcrossAllNonLeaders(t *testing.T) {
	store := NewMemoryStore()
	for i := 0; i < 300; i++ {
		_ = store.Record(contracts.Outcome{Job: job, Model: "leader", Success: 1})
		_ = store.Record(contracts.Outcome{Job: job, Model: "x", Success: 0})
		_ = store.Record(contracts.Outcome{Job: job, Model: "y", Success: 0})
	}
	r := NewThompson([]string{"leader", "x", "y"}, routerCfg(300, 0.5), newRNG(2), store, AllowAll{})
	seen := map[string]int{}
	for i := 0; i < 4000; i++ {
		m, _ := r.Choose(job)
		seen[m]++
	}
	for _, m := range []string{"x", "y"} {
		if seen[m] < 800 || seen[m] > 1200 {
			t.Errorf("%s chosen %d times, want about 1000", m, seen[m])
		}
	}
}

func TestLeaderTieGoesToTheFirstModel(t *testing.T) {
	// With a floor of 1 the non-leader is always picked, so the leader of a
	// dead heat must be the first-listed model.
	r := NewThompson([]string{"first", "second"}, routerCfg(10, 1), newRNG(1), NewMemoryStore(), AllowAll{})
	for i := 0; i < 20; i++ {
		if m, _ := r.Choose(job); m != "second" {
			t.Fatalf("Choose = %q, want second (first leads the tie)", m)
		}
	}
}

func TestPosteriorUsesFractionalRewardOverTheWindow(t *testing.T) {
	cfg := routerCfg(3, 0)
	cfg.CostWeight = 0.5
	r := NewThompson([]string{"m"}, cfg, newRNG(1), NewMemoryStore(), AllowAll{})
	rec := func(o contracts.Outcome) {
		t.Helper()
		o.Job, o.Model = job, "m"
		if err := r.Record(o); err != nil {
			t.Fatal(err)
		}
	}
	// Outside the window of 3: must be ignored.
	rec(contracts.Outcome{Success: 0})
	rec(contracts.Outcome{Success: 0})
	// Rewards: 1, 0.5, and 1 - 0.5*0.5 = 0.75.
	rec(contracts.Outcome{Success: 1})
	rec(contracts.Outcome{Success: 0.5})
	rec(contracts.Outcome{Success: 1, CostUSD: CostScaleUSD / 2})
	p, err := r.Posterior(job, "m")
	if err != nil {
		t.Fatal(err)
	}
	if !near(p.Alpha, 1+2.25, 1e-9) || !near(p.Beta, 1+0.75, 1e-9) {
		t.Errorf("posterior = %+v, want Beta(3.25, 1.75)", p)
	}
	if !near(p.Mean(), 3.25/5, 1e-9) {
		t.Errorf("mean = %v", p.Mean())
	}
}

func TestPosteriorOfUntriedModelIsUniform(t *testing.T) {
	r := NewThompson([]string{"m"}, routerCfg(5, 0), newRNG(1), NewMemoryStore(), AllowAll{})
	p, _ := r.Posterior(job, "m")
	if p.Alpha != 1 || p.Beta != 1 || p.Mean() != 0.5 {
		t.Errorf("posterior = %+v", p)
	}
}

func TestRecordRejectsInvalidOutcomes(t *testing.T) {
	r := NewThompson([]string{"m"}, routerCfg(5, 0), newRNG(1), NewMemoryStore(), AllowAll{})
	if err := r.Record(contracts.Outcome{Job: job, Model: "m", Success: 2}); err == nil {
		t.Fatal("want a validation error")
	}
}

type brokenStore struct{ err error }

func (b brokenStore) Record(contracts.Outcome) error { return b.err }
func (b brokenStore) Recent(contracts.JobType, string, int) ([]contracts.Outcome, error) {
	return nil, b.err
}

func TestStoreErrorsPropagate(t *testing.T) {
	boom := errors.New("disk on fire")
	r := NewThompson([]string{"m"}, routerCfg(5, 0), newRNG(1), brokenStore{boom}, AllowAll{})
	if err := r.Record(contracts.Outcome{Job: job, Model: "m", Success: 1}); !errors.Is(err, boom) {
		t.Errorf("Record err = %v", err)
	}
	if _, err := r.Choose(job); !errors.Is(err, boom) {
		t.Errorf("Choose err = %v", err)
	}
	if _, err := r.Posterior(job, "m"); !errors.Is(err, boom) {
		t.Errorf("Posterior err = %v", err)
	}
}

func TestSameSeedSameChoices(t *testing.T) {
	run := func() string {
		s := newSim(t, 9, routerCfg(50, 0.1), map[string]float64{"a": 0.7, "b": 0.5})
		out := ""
		for i := 0; i < 60; i++ {
			out += s.round()
		}
		return out
	}
	if a, b := run(), run(); a != b {
		t.Errorf("same seed produced different choices:\n%s\n%s", a, b)
	}
}

func TestConcurrentUseIsSafe(t *testing.T) {
	r := NewThompson([]string{"a", "b"}, routerCfg(2000, 0.1), newRNG(1), NewMemoryStore(), AllowAll{})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				m, err := r.Choose(job)
				if err == nil {
					err = r.Record(contracts.Outcome{Job: job, Model: m, Success: 1})
				}
				if err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	pa, _ := r.Posterior(job, "a")
	pb, _ := r.Posterior(job, "b")
	if got := pa.Alpha + pb.Alpha - 2; got != 800 {
		t.Errorf("recorded %v outcomes, want 800", got)
	}
}

// zeroFirst is a rand.Source whose very first value is 0 (so the first
// Float64 is exactly 0) and which then behaves like a seeded source.
type zeroFirst struct {
	rand.Source
	used bool
}

func (z *zeroFirst) Int63() int64 {
	if !z.used {
		z.used = true
		return 0
	}
	return z.Source.Int63()
}

func TestZeroExploreFloorNeverExploresEvenOnAZeroDraw(t *testing.T) {
	store := NewMemoryStore()
	for i := 0; i < 100; i++ {
		_ = store.Record(contracts.Outcome{Job: job, Model: "leader", Success: 1})
		_ = store.Record(contracts.Outcome{Job: job, Model: "loser", Success: 0})
	}
	rng := rand.New(&zeroFirst{Source: rand.NewSource(1)})
	r := NewThompson([]string{"leader", "loser"}, routerCfg(100, 0), rng, store, AllowAll{})
	if m, _ := r.Choose(job); m != "leader" {
		t.Fatalf("Choose = %q; a floor of 0 must never explore", m)
	}
}
