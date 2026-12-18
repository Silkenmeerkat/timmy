package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
		[]any{string(job), since}, func(sc scanner) (contracts.Outcome, error) {
			var (
				o   contracts.Outcome
				job string
			)
			err := sc.Scan(&job, &o.Model, &o.Success, &o.CostUSD, &o.LatencyMS)
			o.Job = contracts.JobType(job)
			return o, err
		})
	if err != nil {
		return nil, fmt.Errorf("memory: outcomes: %w", err)
	}
	return out, nil
}

// EvalResult is one skill-eval qualification run of a model on a job.
type EvalResult struct {
	Job    contracts.JobType
	Model  string
	Score  float64 // 0.0-1.0
	Passed bool
	At     time.Time // set by the store on record
}

// RecordEval stores an eval result, stamped with the store's clock.
func (s *Store) RecordEval(ctx context.Context, e EvalResult) error {
	if !e.Job.Valid() {
		return fmt.Errorf("memory: record eval: unknown job type %q", e.Job)
	}
	if e.Model == "" {
		return errors.New("memory: record eval: model must not be empty")
	}
	if !(e.Score >= 0 && e.Score <= 1) {
		return fmt.Errorf("memory: record eval: score must be within [0, 1], got %v", e.Score)
	}
	passed := 0
	if e.Passed {
		passed = 1
	}
	return s.insertWithID(ctx, "skill_evals", `INSERT INTO skill_evals (id, at, job, model, score, passed) VALUES (?, ?, ?, ?, ?, ?)`,
		s.clock.Now().UnixNano(), string(e.Job), e.Model, e.Score, passed)
}

// Evals returns the eval results recorded for job, oldest first.
func (s *Store) Evals(ctx context.Context, job contracts.JobType) ([]EvalResult, error) {
	out, err := queryAll(ctx, s.db, s.d, `SELECT at, job, model, score, passed FROM skill_evals WHERE job = ? ORDER BY id`,
		[]any{string(job)}, func(sc scanner) (EvalResult, error) {
			var (
				e      EvalResult
				at     int64
				job    string
				passed int
			)
			err := sc.Scan(&at, &job, &e.Model, &e.Score, &passed)
			e.At, e.Job, e.Passed = fromNanos(at), contracts.JobType(job), passed == 1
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
