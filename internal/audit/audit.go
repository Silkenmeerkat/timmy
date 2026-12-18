// Package audit defines where audit events go. The durable, append-only
// implementation lives in internal/memory; this package holds the interface
// and two in-process sinks.
package audit

import (
	"slices"
	"sync"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Sink receives audit events. Implementations must be append-only.
type Sink interface {
	Audit(e contracts.AuditEvent) error
}

// Discard drops every event. Use only where no audit trail is required.
type Discard struct{}

// Audit drops e.
func (Discard) Audit(contracts.AuditEvent) error { return nil }

// Recorder keeps events in memory, in order. It is safe for concurrent use.
type Recorder struct {
	mu     sync.Mutex
	events []contracts.AuditEvent
}

// Audit appends e.
func (r *Recorder) Audit(e contracts.AuditEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return nil
}

// Events returns a copy of the recorded events.
func (r *Recorder) Events() []contracts.AuditEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

// Kinds returns the kind of each recorded event, in order.
func (r *Recorder) Kinds() []string {
	events := r.Events()
	kinds := make([]string, len(events))
	for i, e := range events {
		kinds[i] = e.Kind
	}
	return kinds
}
