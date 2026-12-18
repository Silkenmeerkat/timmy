// Package contracts holds the shared types every Timmy component exchanges:
// resources, Facts, Findings, Stories, ExperimentRequests, policy decisions,
// routing outcomes and audit events.
//
// The package is orchestrator-owned and frozen during work packages. Every
// type with invariants exposes Validate, and constructors (NewFact,
// NewFinding, NewAuditEvent) compute stable ids and normalise values so that
// in-memory and decoded-from-storage values behave identically.
package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// ValidationError reports a single violated invariant on a contract field.
type ValidationError struct {
	Type  string // contract name in snake_case, e.g. "finding"
	Field string // JSON field name, e.g. "evidence"
	Msg   string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("contracts: %s.%s: %s", e.Type, e.Field, e.Msg)
}

func invalid(typ, field, format string, args ...any) error {
	return &ValidationError{Type: typ, Field: field, Msg: fmt.Sprintf(format, args...)}
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

// idLen is the number of hex characters kept from a SHA-256 digest for ids:
// 64 bits is ample to avoid collisions within one scan.
const idLen = 16

// stableID hashes parts joined by NUL so that ("ab","c") and ("a","bc") differ.
func stableID(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])[:idLen]
}

// firstBlank returns the index of the first blank string, or -1.
func firstBlank(ss []string) int {
	for i, s := range ss {
		if blank(s) {
			return i
		}
	}
	return -1
}
