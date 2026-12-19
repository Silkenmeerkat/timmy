package contracts

import (
	"slices"
	"strings"
)

// Severity ranks how bad a Finding is.
type Severity string

// Severities, lowest to highest.
const (
	SeverityLow      Severity = "low"
	SeverityMedium   Severity = "medium"
	SeverityHigh     Severity = "high"
	SeverityCritical Severity = "critical"
)

var severityOrder = []Severity{SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical}

// Rank is 1 (low) to 4 (critical), or 0 for an unknown severity.
func (s Severity) Rank() int { return slices.Index(severityOrder, s) + 1 }

// Valid reports whether s is a known severity.
func (s Severity) Valid() bool { return s.Rank() > 0 }

// ParseSeverity parses s case-insensitively, ignoring surrounding space.
func ParseSeverity(s string) (Severity, error) {
	sev := Severity(strings.ToLower(strings.TrimSpace(s)))
	if !sev.Valid() {
		return "", invalid("severity", "value", "unknown severity %q (want low, medium, high, critical)", s)
	}
	return sev, nil
}

// CheckMeta describes a deterministic Check.
type CheckMeta struct {
	ID              string   `json:"id"` // "aws.rds.backup_retention"
	Title           string   `json:"title"`
	Provider        string   `json:"provider"`
	ResourceKinds   []string `json:"resource_kinds"`
	DefaultSeverity Severity `json:"default_severity"`
	Tags            []string `json:"tags,omitempty"` // "backup", "availability", ...
	Serious         bool     `json:"serious"`        // true → persona switches to plain language
	Docs            string   `json:"docs"`           // explanation + remediation guidance
}

// Validate checks required metadata is present.
func (m CheckMeta) Validate() error {
	const typ = "check_meta"
	if blank(m.ID) {
		return invalid(typ, "id", "must not be empty")
	}
	if blank(m.Title) {
		return invalid(typ, "title", "must not be empty")
	}
	if blank(m.Provider) {
		return invalid(typ, "provider", "must not be empty")
	}
	if len(m.ResourceKinds) == 0 {
		return invalid(typ, "resource_kinds", "requires at least one resource kind")
	}
	if !m.DefaultSeverity.Valid() {
		return invalid(typ, "default_severity", "unknown severity %q", m.DefaultSeverity)
	}
	if blank(m.Docs) {
		return invalid(typ, "docs", "must not be empty")
	}
	return nil
}

// Finding is a deterministic result of a Check against Facts.
type Finding struct {
	ID             string      `json:"id"`
	CheckID        string      `json:"check_id"`
	Resource       ResourceRef `json:"resource"`
	Severity       Severity    `json:"severity"`
	Title          string      `json:"title"`
	Detail         string      `json:"detail"`   // deterministic, human-readable, no persona
	Evidence       []string    `json:"evidence"` // Fact ids, at least one
	BlastRadius    string      `json:"blast_radius"`
	Remediation    string      `json:"remediation"`
	ExperimentHint string      `json:"experiment_hint,omitempty"` // catalog action id
}

// FindingInput carries the check-specific parts of a Finding. Severity and
// Title default to the CheckMeta values when empty.
type FindingInput struct {
	Severity       Severity
	Title          string
	Detail         string
	Evidence       []string
	BlastRadius    string
	Remediation    string
	ExperimentHint string
}

// FindingID is the stable id for a check firing on a resource.
func FindingID(checkID string, r ResourceRef) string {
	return stableID(checkID, string(r.Provider), r.Account, r.Kind, r.ID)
}

// NewFinding builds and validates a Finding for meta on resource r.
func NewFinding(meta CheckMeta, r ResourceRef, in FindingInput) (Finding, error) {
	if err := meta.Validate(); err != nil {
		return Finding{}, err
	}
	f := Finding{
		ID:             FindingID(meta.ID, r),
		CheckID:        meta.ID,
		Resource:       r,
		Severity:       cmpOr(in.Severity, meta.DefaultSeverity),
		Title:          cmpOr(in.Title, meta.Title),
		Detail:         in.Detail,
		Evidence:       slices.Clone(in.Evidence),
		BlastRadius:    in.BlastRadius,
		Remediation:    in.Remediation,
		ExperimentHint: in.ExperimentHint,
	}
	if err := f.Validate(); err != nil {
		return Finding{}, err
	}
	return f, nil
}

func cmpOr[T ~string](v, fallback T) T {
	if v == "" {
		return fallback
	}
	return v
}

// Validate enforces every Finding invariant, including "no finding without
// evidence" (safety rule 3).
func (f Finding) Validate() error {
	const typ = "finding"
	if blank(f.CheckID) {
		return invalid(typ, "check_id", "must not be empty")
	}
	if err := f.Resource.Validate(); err != nil {
		return err
	}
	if want := FindingID(f.CheckID, f.Resource); f.ID != want {
		return invalid(typ, "id", "got %q, want %q (sha256 of check_id and the resource identity)", f.ID, want)
	}
	if !f.Severity.Valid() {
		return invalid(typ, "severity", "unknown severity %q", f.Severity)
	}
	if blank(f.Title) {
		return invalid(typ, "title", "must not be empty")
	}
	if blank(f.Detail) {
		return invalid(typ, "detail", "must not be empty")
	}
	if len(f.Evidence) == 0 {
		return invalid(typ, "evidence", "requires at least one fact id")
	}
	if firstBlank(f.Evidence) >= 0 {
		return invalid(typ, "evidence", "entry %d is empty", firstBlank(f.Evidence))
	}
	if blank(f.BlastRadius) {
		return invalid(typ, "blast_radius", "must not be empty")
	}
	if blank(f.Remediation) {
		return invalid(typ, "remediation", "must not be empty")
	}
	return nil
}
