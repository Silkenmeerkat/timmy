package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// AuditLog is the append-only audit repository. It deliberately exposes no
// update or delete methods; a reflection test pins its method set, and a
// query-log test proves no SQL statement ever mutates audit_events.
type AuditLog struct{ s *Store }

// AuditLog returns the audit repository.
func (s *Store) AuditLog() *AuditLog { return s.audit }

// Audit appends e to the audit log. It makes *Store an audit.Sink.
func (s *Store) Audit(e contracts.AuditEvent) error { return s.audit.Append(context.Background(), e) }

// Append validates e and adds it to the log.
func (a *AuditLog) Append(ctx context.Context, e contracts.AuditEvent) error {
	norm, err := contracts.NewAuditEvent(e.At, e.Kind, e.Actor, e.Payload)
	if err != nil {
		return fmt.Errorf("memory: audit: %w", err)
	}
	payload, err := json.Marshal(norm.Payload)
	if err != nil {
		return fmt.Errorf("memory: audit payload: %w", err)
	}
	a.s.idMu.Lock()
	defer a.s.idMu.Unlock()
	id, err := nextID(ctx, a.s.db, "audit_events")
	if err != nil {
		return fmt.Errorf("memory: audit: %w", err)
	}
	_, err = a.s.db.ExecContext(ctx, a.s.d.bind(`INSERT INTO audit_events (id, at, kind, actor, payload) VALUES (?, ?, ?, ?, ?)`),
		id, norm.At.UnixNano(), norm.Kind, norm.Actor, string(payload))
	if err != nil {
		return fmt.Errorf("memory: audit: %w", err)
	}
	return nil
}

// Events returns every audit event in append order.
func (a *AuditLog) Events(ctx context.Context) ([]contracts.AuditEvent, error) {
	out, err := queryAll(ctx, a.s, `SELECT at, kind, actor, payload FROM audit_events ORDER BY id`, nil,
		func(sc scanner) (contracts.AuditEvent, error) {
			var (
				at              int64
				kind, actor, js string
			)
			if err := sc.Scan(&at, &kind, &actor, &js); err != nil {
				return contracts.AuditEvent{}, err
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(js), &payload); err != nil {
				return contracts.AuditEvent{}, fmt.Errorf("decode payload: %w", err)
			}
			return contracts.AuditEvent{At: time.Unix(0, at).UTC(), Kind: kind, Actor: actor, Payload: payload}, nil
		})
	if err != nil {
		return nil, fmt.Errorf("memory: read audit events: %w", err)
	}
	return out, nil
}
