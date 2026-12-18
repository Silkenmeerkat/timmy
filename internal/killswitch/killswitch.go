// Package killswitch implements `timmy grounded`: a lock file in the state
// directory that every command checks before doing anything (safety rule 7).
//
// The switch fails closed: if the lock file exists but cannot be read or
// parsed, Timmy is treated as grounded.
package killswitch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FileName is the lock file's name inside the state directory.
const FileName = "GROUNDED"

const (
	dirMode  = 0o700 // state dir holds the audit DB; owner only
	fileMode = 0o600
)

// Switch is the kill switch rooted at a state directory (e.g. ".timmy").
type Switch struct{ Dir string }

// State describes whether Timmy is grounded, and why.
type State struct {
	Grounded bool      `json:"grounded"`
	Reason   string    `json:"reason,omitempty"`
	By       string    `json:"by,omitempty"`
	At       time.Time `json:"at,omitzero"`
}

func (s Switch) path() string { return filepath.Join(s.Dir, FileName) }

// Engage grounds Timmy, creating the state directory if needed.
func (s Switch) Engage(reason, by string, at time.Time) error {
	if err := os.MkdirAll(s.Dir, dirMode); err != nil {
		return fmt.Errorf("killswitch: %w", err)
	}
	// Marshalling a State cannot fail: it has only strings, a bool and a time.
	data, _ := json.Marshal(State{Grounded: true, Reason: reason, By: by, At: at.UTC()})
	if err := os.WriteFile(s.path(), data, fileMode); err != nil {
		return fmt.Errorf("killswitch: %w", err)
	}
	return nil
}

// Release lets Timmy out again. Releasing when not grounded is a no-op.
func (s Switch) Release() error {
	if err := os.Remove(s.path()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("killswitch: %w", err)
	}
	return nil
}

// Status reports the current state, failing closed on unreadable lock files.
func (s Switch) Status() State {
	data, err := os.ReadFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return State{}
	}
	if err != nil {
		return State{Grounded: true, Reason: "lock file unreadable: " + err.Error()}
	}
	if strings.TrimSpace(string(data)) == "" {
		return State{Grounded: true}
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{Grounded: true, Reason: "lock file unreadable: " + err.Error()}
	}
	st.Grounded = true
	return st
}

// Message is the line printed when a command refuses to run.
func (st State) Message() string {
	var b strings.Builder
	b.WriteString("Timmy is grounded")
	if st.Reason != "" {
		fmt.Fprintf(&b, ": %s", st.Reason)
	}
	if st.By != "" {
		fmt.Fprintf(&b, " (by %s)", st.By)
	}
	b.WriteString(". Run `timmy ungrounded` to let him out.")
	return b.String()
}
