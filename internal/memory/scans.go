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

// Status is where a finding is in its life.
type Status string

// Finding statuses.
const (
	StatusOpen      Status = "open"
	StatusFixed     Status = "fixed"
	StatusDismissed Status = "dismissed"
)

// DefaultGrudgeThreshold is how many scans make a finding a grudge.
const DefaultGrudgeThreshold = 2

var (
	// ErrNoScans means the requested scan does not exist (or none do).
	ErrNoScans = errors.New("memory: no such scan")
	// ErrNotFound means the requested finding does not exist.
	ErrNotFound = errors.New("memory: not found")
)

// TrackedFinding is a Finding with its history across scans.
type TrackedFinding struct {
	Finding   contracts.Finding
	Status    Status
	FirstSeen time.Time
	LastSeen  time.Time
	TimesSeen int
}

// Delta says what one scan changed.
type Delta struct {
	New       []string // finding ids seen for the first time
	Recurring []string // seen before and seen again
	Fixed     []string // were open, not seen in this scan, now fixed
}

// Scan is everything recorded for one scan.
type Scan struct {
	ID        int64
	StartedAt time.Time
	Facts     []contracts.Fact
	Findings  []TrackedFinding // findings seen in this scan
	Stories   []contracts.Story
	Drafts    []contracts.ExperimentDraft
}

func fromNanos(n int64) time.Time { return time.Unix(0, n).UTC() }

// StartScan records the start of a scan and returns its id.
func (s *Store) StartScan(ctx context.Context) (int64, error) {
	s.idMu.Lock()
	defer s.idMu.Unlock()
	id, err := nextID(ctx, s.db, "scans")
	if err != nil {
		return 0, fmt.Errorf("memory: start scan: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, s.d.bind(`INSERT INTO scans (id, started_at) VALUES (?, ?)`), id, s.clock.Now().UnixNano()); err != nil {
		return 0, fmt.Errorf("memory: start scan: %w", err)
	}
	return id, nil
}

// RecordFacts stores the fact snapshot for scan; a later fact with the same id
// replaces an earlier one.
func (s *Store) RecordFacts(ctx context.Context, scan int64, facts []contracts.Fact) error {
	err := inTx(ctx, s.db, func(tx *sql.Tx) error {
		for _, f := range facts {
			if f.ID == "" || f.Key == "" {
				return fmt.Errorf("fact %q: id and key are required", f.ID)
			}
			if err := f.Resource.Validate(); err != nil {
				return err
			}
			data, err := encodeJSON(f)
			if err != nil {
				return fmt.Errorf("encode fact %s: %w", f.ID, err)
			}
			if _, err := tx.ExecContext(ctx, s.d.bind(`INSERT INTO facts (scan_id, fact_id, data) VALUES (?, ?, ?)
				ON CONFLICT (scan_id, fact_id) DO UPDATE SET data = excluded.data`), scan, f.ID, data); err != nil {
				return fmt.Errorf("store fact %s: %w", f.ID, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("memory: record facts: %w", err)
	}
	return nil
}

// RecordFindings folds the findings of scan into the history: new findings
// start at times_seen 1, repeats gain a sighting (fixed ones reopen,
// dismissed ones stay dismissed), and open findings absent from this scan
// become fixed. Recording the same scan twice does not count sightings twice.
//
// ran lists the providers the scan actually covered: only open findings on
// resources of those providers can become fixed, so a Terraform-only scan never
// marks AWS findings fixed. With no providers listed, the scan is taken to
// have covered every provider.
func (s *Store) RecordFindings(ctx context.Context, scan int64, findings []contracts.Finding, ran ...contracts.Provider) (Delta, error) {
	var d Delta
	for _, p := range ran {
		if !p.Valid() {
			return Delta{}, fmt.Errorf("memory: record findings: unknown provider %q", p)
		}
	}
	err := inTx(ctx, s.db, func(tx *sql.Tx) error {
		seen := map[string]bool{}
		now := s.clock.Now().UnixNano()
		for _, f := range findings {
			if seen[f.ID] {
				continue
			}
			seen[f.ID] = true
			if err := f.Validate(); err != nil {
				return err
			}
			data, err := encodeJSON(f)
			if err != nil {
				return fmt.Errorf("encode finding %s: %w", f.ID, err)
			}
			isNew, err := s.upsertFinding(ctx, tx, scan, f, data, now)
			if err != nil {
				return fmt.Errorf("store finding %s: %w", f.ID, err)
			}
			if isNew {
				d.New = append(d.New, f.ID)
			} else {
				d.Recurring = append(d.Recurring, f.ID)
			}
		}
		fixed, err := s.markFixed(ctx, tx, scan, ran)
		if err != nil {
			return fmt.Errorf("mark fixed: %w", err)
		}
		d.Fixed = fixed
		return nil
	})
	if err != nil {
		return Delta{}, fmt.Errorf("memory: record findings: %w", err)
	}
	return d, nil
}

// markFixed marks open findings not seen in scan as fixed, restricted to the
// providers in ran (all providers when empty), and returns their ids sorted.
func (s *Store) markFixed(ctx context.Context, tx *sql.Tx, scan int64, ran []contracts.Provider) ([]string, error) {
	unseen, err := queryAll(ctx, tx, s.d, `SELECT data FROM findings WHERE status = 'open' AND last_scan_id <> ?`,
		[]any{scan}, decodeData[contracts.Finding])
	if err != nil {
		return nil, err
	}
	var fixed []string
	for _, f := range unseen {
		if len(ran) > 0 && !slices.Contains(ran, f.Resource.Provider) {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.d.bind(`UPDATE findings SET status = 'fixed' WHERE id = ?`), f.ID); err != nil {
			return nil, err
		}
		fixed = append(fixed, f.ID)
	}
	slices.Sort(fixed)
	return fixed, nil
}

// upsertFinding inserts f or records another sighting; it reports whether f is new.
func (s *Store) upsertFinding(ctx context.Context, tx *sql.Tx, scan int64, f contracts.Finding, data string, now int64) (bool, error) {
	var lastScan int64
	err := tx.QueryRowContext(ctx, s.d.bind(`SELECT last_scan_id FROM findings WHERE id = ?`), f.ID).Scan(&lastScan)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, s.d.bind(`INSERT INTO findings (id, check_id, resource_id, severity, status, first_seen, last_seen, times_seen, last_scan_id, data)
			VALUES (?, ?, ?, ?, 'open', ?, ?, 1, ?, ?)`), f.ID, f.CheckID, f.Resource.ID, string(f.Severity), now, now, scan, data)
		return true, err
	}
	if err != nil {
		return false, err
	}
	increment := 1
	if lastScan == scan {
		increment = 0
	}
	_, err = tx.ExecContext(ctx, s.d.bind(`UPDATE findings SET
			status = CASE WHEN status = 'dismissed' THEN 'dismissed' ELSE 'open' END,
			last_seen = ?, times_seen = times_seen + ?, last_scan_id = ?, severity = ?, data = ?
			WHERE id = ?`), now, increment, scan, string(f.Severity), data, f.ID)
	return false, err
}

// Dismiss marks a finding as dismissed: it keeps being tracked but is never
// reported as open or fixed.
func (s *Store) Dismiss(ctx context.Context, findingID string) error {
	var id string
	err := s.db.QueryRowContext(ctx, s.d.bind(`UPDATE findings SET status = 'dismissed' WHERE id = ? RETURNING id`), findingID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("memory: dismiss %q: %w", findingID, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("memory: dismiss %q: %w", findingID, err)
	}
	return nil
}

const trackedColumns = `status, first_seen, last_seen, times_seen, data`

func decodeTracked(sc scanner) (TrackedFinding, error) {
	var (
		status      string
		first, last int64
		times       int
		data        string
	)
	if err := sc.Scan(&status, &first, &last, &times, &data); err != nil {
		return TrackedFinding{}, err
	}
	f, err := decodeJSON[contracts.Finding](data)
	if err != nil {
		return TrackedFinding{}, fmt.Errorf("decode finding: %w", err)
	}
	return TrackedFinding{Finding: f, Status: Status(status), FirstSeen: fromNanos(first), LastSeen: fromNanos(last), TimesSeen: times}, nil
}

// Findings lists tracked findings with the given status ("" lists all).
func (s *Store) Findings(ctx context.Context, status Status) ([]TrackedFinding, error) {
	out, err := queryAll(ctx, s.db, s.d, `SELECT `+trackedColumns+` FROM findings WHERE (? = '' OR status = ?) ORDER BY first_seen, id`,
		[]any{string(status), string(status)}, decodeTracked)
	if err != nil {
		return nil, fmt.Errorf("memory: list findings: %w", err)
	}
	return out, nil
}

// Grudges lists open findings seen in at least minTimesSeen scans (default 2
// when minTimesSeen < 1), most-seen first.
func (s *Store) Grudges(ctx context.Context, minTimesSeen int) ([]TrackedFinding, error) {
	if minTimesSeen < 1 {
		minTimesSeen = DefaultGrudgeThreshold
	}
	out, err := queryAll(ctx, s.db, s.d, `SELECT `+trackedColumns+` FROM findings WHERE status = 'open' AND times_seen >= ? ORDER BY times_seen DESC, id`,
		[]any{minTimesSeen}, decodeTracked)
	if err != nil {
		return nil, fmt.Errorf("memory: grudges: %w", err)
	}
	return out, nil
}

// RecordStories replaces the stories stored for scan.
func (s *Store) RecordStories(ctx context.Context, scan int64, stories []contracts.Story) error {
	return s.replaceIndexed(ctx, "stories", scan, len(stories), func(i int) (string, error) {
		if err := stories[i].Validate(); err != nil {
			return "", err
		}
		return encodeJSON(stories[i])
	})
}

// RecordDrafts replaces the experiment drafts stored for scan.
func (s *Store) RecordDrafts(ctx context.Context, scan int64, drafts []contracts.ExperimentDraft) error {
	return s.replaceIndexed(ctx, "drafts", scan, len(drafts), func(i int) (string, error) {
		if err := drafts[i].Validate(); err != nil {
			return "", err
		}
		return encodeJSON(drafts[i])
	})
}

func (s *Store) replaceIndexed(ctx context.Context, table string, scan int64, n int, encode func(int) (string, error)) error {
	err := inTx(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.d.bind(`DELETE FROM `+table+` WHERE scan_id = ?`), scan); err != nil {
			return err
		}
		for i := range n {
			data, err := encode(i)
			if err != nil {
				return fmt.Errorf("item %d: %w", i, err)
			}
			if _, err := tx.ExecContext(ctx, s.d.bind(`INSERT INTO `+table+` (scan_id, idx, data) VALUES (?, ?, ?)`), scan, i, data); err != nil {
				return fmt.Errorf("item %d: %w", i, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("memory: record %s: %w", table, err)
	}
	return nil
}

// LatestScan returns the most recent scan with everything recorded for it, or
// ErrNoScans.
func (s *Store) LatestScan(ctx context.Context) (Scan, error) {
	return s.loadScan(ctx, `SELECT id, started_at FROM scans ORDER BY id DESC LIMIT 1`)
}

// ScanByID returns one scan, or ErrNoScans.
func (s *Store) ScanByID(ctx context.Context, id int64) (Scan, error) {
	return s.loadScan(ctx, `SELECT id, started_at FROM scans WHERE id = ?`, id)
}

func (s *Store) loadScan(ctx context.Context, query string, args ...any) (Scan, error) {
	var (
		sc      Scan
		started int64
	)
	err := s.db.QueryRowContext(ctx, s.d.bind(query), args...).Scan(&sc.ID, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return Scan{}, ErrNoScans
	}
	if err != nil {
		return Scan{}, fmt.Errorf("memory: load scan: %w", err)
	}
	sc.StartedAt = fromNanos(started)
	id := []any{sc.ID}
	if sc.Facts, err = queryAll(ctx, s.db, s.d, `SELECT data FROM facts WHERE scan_id = ? ORDER BY fact_id`, id, decodeData[contracts.Fact]); err != nil {
		return Scan{}, fmt.Errorf("memory: load facts: %w", err)
	}
	if sc.Findings, err = queryAll(ctx, s.db, s.d, `SELECT `+trackedColumns+` FROM findings WHERE last_scan_id = ? ORDER BY id`, id, decodeTracked); err != nil {
		return Scan{}, fmt.Errorf("memory: load findings: %w", err)
	}
	if sc.Stories, err = queryAll(ctx, s.db, s.d, `SELECT data FROM stories WHERE scan_id = ? ORDER BY idx`, id, decodeData[contracts.Story]); err != nil {
		return Scan{}, fmt.Errorf("memory: load stories: %w", err)
	}
	if sc.Drafts, err = queryAll(ctx, s.db, s.d, `SELECT data FROM drafts WHERE scan_id = ? ORDER BY idx`, id, decodeData[contracts.ExperimentDraft]); err != nil {
		return Scan{}, fmt.Errorf("memory: load drafts: %w", err)
	}
	return sc, nil
}

// decodeData decodes a single JSON "data" column into T.
func decodeData[T any](sc scanner) (T, error) {
	var (
		data string
		zero T
	)
	if err := sc.Scan(&data); err != nil {
		return zero, err
	}
	v, err := decodeJSON[T](data)
	if err != nil {
		return zero, fmt.Errorf("decode: %w", err)
	}
	return v, nil
}
