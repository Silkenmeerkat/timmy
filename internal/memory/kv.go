package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// CacheGet returns the cached value for key, if any.
func (s *Store) CacheGet(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, s.d.bind(`SELECT value FROM llm_cache WHERE cache_key = ?`), key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("memory: cache get: %w", err)
	}
	return v, true, nil
}

// CachePut stores value under key, replacing any previous value.
func (s *Store) CachePut(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, s.d.bind(`INSERT INTO llm_cache (cache_key, value, created_at) VALUES (?, ?, ?)
		ON CONFLICT (cache_key) DO UPDATE SET value = excluded.value, created_at = excluded.created_at`), key, value, s.clock.Now().UnixNano())
	if err != nil {
		return fmt.Errorf("memory: cache put: %w", err)
	}
	return nil
}

// RecordOutcome stores one router outcome.
func (s *Store) RecordOutcome(ctx context.Context, o contracts.Outcome) error {
	if err := o.Validate(); err != nil {
		return fmt.Errorf("memory: record outcome: %w", err)
	}
	return s.insertWithID(ctx, "router_outcomes", `INSERT INTO router_outcomes (id, at, job, model, success, cost_usd, latency_ms) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		s.clock.Now().UnixNano(), string(o.Job), o.Model, o.Success, o.CostUSD, o.LatencyMS)
}

// Outcomes returns the outcomes recorded for job within window of now, oldest
// first. A window <= 0 returns every outcome for the job.
func (s *Store) Outcomes(ctx context.Context, job contracts.JobType, window time.Duration) ([]contracts.Outcome, error) {
	since := int64(0)
	if window > 0 {
		since = s.clock.Now().Add(-window).UnixNano()
	}
	out, err := queryAll(ctx, s.db, s.d, `SELECT job, model, success, cost_usd, latency_ms FROM router_outcomes WHERE job = ? AND at >= ? ORDER BY id`,
		[]any{string(job), since}, scanOutcome)
	if err != nil {
		return nil, fmt.Errorf("memory: outcomes: %w", err)
	}
	return out, nil
}

// EvalResult is one skill-eval qualification run of a model on a skill/job, in
// the router's eval-results format (passed of total cases).
type EvalResult struct {
	Skill  string
	Job    contracts.JobType
	Model  string
	Passed int
	Total  int
	At     time.Time // set by the store on record
}

// RecordEval stores an eval result, stamped with the store's clock.
func (s *Store) RecordEval(ctx context.Context, e EvalResult) error {
	if !e.Job.Valid() {
		return fmt.Errorf("memory: record eval: unknown job type %q", e.Job)
	}
	if e.Skill == "" || e.Model == "" {
		return errors.New("memory: record eval: skill and model must not be empty")
	}
	if e.Total < 1 || e.Passed < 0 || e.Passed > e.Total {
		return fmt.Errorf("memory: record eval: need 0 <= passed <= total and total >= 1, got %d of %d", e.Passed, e.Total)
	}
	return s.insertWithID(ctx, "skill_evals", `INSERT INTO skill_evals (id, at, skill, job, model, passed, total) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		s.clock.Now().UnixNano(), e.Skill, string(e.Job), e.Model, e.Passed, e.Total)
}

// Evals returns the eval results recorded for job, oldest first.
func (s *Store) Evals(ctx context.Context, job contracts.JobType) ([]EvalResult, error) {
	out, err := queryAll(ctx, s.db, s.d, `SELECT at, skill, job, model, passed, total FROM skill_evals WHERE job = ? ORDER BY id`,
		[]any{string(job)}, func(sc scanner) (EvalResult, error) {
			var (
				e   EvalResult
				at  int64
				job string
			)
			err := sc.Scan(&at, &e.Skill, &job, &e.Model, &e.Passed, &e.Total)
			e.At, e.Job = fromNanos(at), contracts.JobType(job)
			return e, err
		})
	if err != nil {
		return nil, fmt.Errorf("memory: evals: %w", err)
	}
	return out, nil
}

// insertWithID inserts a row into table with a fresh integer id; query's
// first placeholder is the id and args supply the rest.
func (s *Store) insertWithID(ctx context.Context, table, query string, args ...any) error {
	s.idMu.Lock()
	defer s.idMu.Unlock()
	id, err := nextID(ctx, s.db, table)
	if err != nil {
		return fmt.Errorf("memory: insert into %s: %w", table, err)
	}
	if _, err := s.db.ExecContext(ctx, s.d.bind(query), append([]any{id}, args...)...); err != nil {
		return fmt.Errorf("memory: insert into %s: %w", table, err)
	}
	return nil
}

// Record stores an outcome; with Recent it makes *Store a router.OutcomeStore.
func (s *Store) Record(o contracts.Outcome) error { return s.RecordOutcome(context.Background(), o) }

// Recent returns up to n of the newest outcomes for (job, model), oldest first.
func (s *Store) Recent(job contracts.JobType, model string, n int) ([]contracts.Outcome, error) {
	if n < 1 {
		return nil, nil
	}
	out, err := queryAll(context.Background(), s.db, s.d, `SELECT job, model, success, cost_usd, latency_ms FROM router_outcomes WHERE job = ? AND model = ? ORDER BY id DESC LIMIT ?`,
		[]any{string(job), model, n}, scanOutcome)
	if err != nil {
		return nil, fmt.Errorf("memory: recent outcomes: %w", err)
	}
	slices.Reverse(out)
	return out, nil
}

func scanOutcome(sc scanner) (contracts.Outcome, error) {
	var (
		o   contracts.Outcome
		job string
	)
	err := sc.Scan(&job, &o.Model, &o.Success, &o.CostUSD, &o.LatencyMS)
	o.Job = contracts.JobType(job)
	return o, err
}
