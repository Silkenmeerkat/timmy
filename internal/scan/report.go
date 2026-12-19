package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/internal/render"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// reportSource is the part of the memory store a report is rebuilt from.
type reportSource interface {
	LatestScan(ctx context.Context) (memory.Scan, error)
	Grudges(ctx context.Context, minTimesSeen int) ([]memory.TrackedFinding, error)
	CacheGet(ctx context.Context, key string) (string, bool, error)
}

// checkErrorsKey is where a scan's check errors are kept: they are not part of
// the scan record, but `timmy report` must show what the scan showed.
func checkErrorsKey(scan int64) string { return fmt.Sprintf("scan/%d/check_errors", scan) }

// saveCheckErrors remembers the check errors of scan for `timmy report`.
func saveCheckErrors(ctx context.Context, s *memory.Store, scan int64, errs []string) error {
	data, _ := json.Marshal(errs) // a []string always marshals
	return s.CachePut(ctx, checkErrorsKey(scan), string(data))
}

// loadReport rebuilds the report of the latest scan from memory. `timmy scan`
// renders exactly this, so `timmy report` produces the same files without
// rescanning. Dismissed findings are left out, and grudges are the open
// findings this scan saw again.
func loadReport(ctx context.Context, s reportSource, cfg config.Config, attitude int) (render.Report, error) {
	sc, err := s.LatestScan(ctx)
	if errors.Is(err, memory.ErrNoScans) {
		return render.Report{}, cli.UsageError(errors.New("there is no scan to report on yet: run `timmy scan` first"))
	}
	if err != nil {
		return render.Report{}, err
	}
	r := render.Report{
		ScanID:      strconv.FormatInt(sc.ID, 10),
		GeneratedAt: sc.StartedAt,
		Level:       cfg.Level,
		Attitude:    attitude,
		FactCount:   len(sc.Facts),
		Stories:     orEmpty(sc.Stories),
		Drafts:      orEmpty(sc.Drafts),
		Facts:       sc.Facts,
		Findings:    []contracts.Finding{},
		Grudges:     []render.Grudge{},
	}
	inScan := map[string]bool{}
	for _, tf := range sc.Findings {
		if tf.Status != memory.StatusDismissed {
			r.Findings = append(r.Findings, tf.Finding)
			inScan[tf.Finding.ID] = true
		}
	}
	grudges, err := s.Grudges(ctx, 0)
	if err != nil {
		return render.Report{}, err
	}
	for _, g := range grudges {
		if inScan[g.Finding.ID] {
			r.Grudges = append(r.Grudges, render.Grudge{Finding: g.Finding, TimesSeen: g.TimesSeen, FirstSeen: g.FirstSeen})
		}
	}
	if r.CheckErrors, err = loadCheckErrors(ctx, s, sc.ID); err != nil {
		return render.Report{}, err
	}
	return r, nil
}

func loadCheckErrors(ctx context.Context, s reportSource, scan int64) ([]string, error) {
	raw, ok, err := s.CacheGet(ctx, checkErrorsKey(scan))
	if err != nil || !ok {
		return nil, err
	}
	var errs []string
	if err := json.Unmarshal([]byte(raw), &errs); err != nil {
		return nil, fmt.Errorf("check errors of scan %d are unreadable: %w", scan, err)
	}
	return errs, nil
}

// orEmpty turns a nil list into an empty one, so reports hold [] rather than null.
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
