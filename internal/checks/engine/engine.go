// Package engine runs registered Checks against a FactIndex. One misbehaving
// check (error, panic, invalid finding) never stops a scan: it is reported as
// a CheckError and the rest carry on.
package engine

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// CheckError reports why one check produced no findings.
type CheckError struct {
	CheckID string
	Err     error
}

// Error implements error.
func (e CheckError) Error() string { return fmt.Sprintf("check %s: %v", e.CheckID, e.Err) }

// Unwrap exposes the underlying error.
func (e CheckError) Unwrap() error { return e.Err }

// Run executes checks in order against facts and returns the merged,
// deduplicated findings sorted by severity (highest first), then title, then
// id. Checks listed in cfg.Checks.Disabled are skipped and cfg's severity
// overrides are applied. When two findings share an id the first wins.
// Once ctx is cancelled, every check not yet started is reported with ctx's
// error instead of running. A check that fails contributes no findings.
func Run(ctx context.Context, facts *contracts.FactIndex, cfg config.Config, checks []check.Check) ([]contracts.Finding, []CheckError) {
	var (
		out  []contracts.Finding
		errs []CheckError
		seen = map[string]bool{}
	)
	for _, c := range checks {
		id := c.Meta().ID
		if slices.Contains(cfg.Checks.Disabled, id) {
			continue
		}
		if err := ctx.Err(); err != nil {
			errs = append(errs, CheckError{CheckID: id, Err: err})
			continue
		}
		found, err := runOne(c, facts, cfg.Checks.SeverityOverrides)
		if err != nil {
			errs = append(errs, CheckError{CheckID: id, Err: err})
			continue
		}
		for _, f := range found {
			if seen[f.ID] {
				continue
			}
			seen[f.ID] = true
			out = append(out, f)
		}
	}
	slices.SortFunc(out, func(a, b contracts.Finding) int {
		return cmp.Or(
			cmp.Compare(b.Severity.Rank(), a.Severity.Rank()),
			strings.Compare(a.Title, b.Title),
			strings.Compare(a.ID, b.ID),
		)
	})
	return out, errs
}

// runOne runs c, converting panics to errors, applying overrides and
// validating every finding.
func runOne(c check.Check, facts *contracts.FactIndex, overrides map[string]contracts.Severity) (found []contracts.Finding, err error) {
	defer func() {
		if r := recover(); r != nil {
			found, err = nil, fmt.Errorf("panic: %v", r)
		}
	}()
	id := c.Meta().ID
	found, err = c.Run(facts)
	if err != nil {
		return nil, err
	}
	sev, overridden := overrides[id]
	for i := range found {
		if overridden {
			found[i].Severity = sev
		}
		if found[i].CheckID != id {
			return nil, fmt.Errorf("finding %s claims check %q", found[i].ID, found[i].CheckID)
		}
		if verr := found[i].Validate(); verr != nil {
			return nil, fmt.Errorf("invalid finding: %w", verr)
		}
	}
	return found, nil
}
