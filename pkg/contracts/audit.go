package contracts

import "time"

// AuditEvent is one append-only audit log entry.
type AuditEvent struct {
	At      time.Time      `json:"at"`
	Kind    string         `json:"kind"`  // "scan.started", "finding", "llm.call", "policy.decision", ...
	Actor   string         `json:"actor"` // "timmy", "user:<name>", "ci"
	Payload map[string]any `json:"payload"`
}

// NewAuditEvent validates its inputs and JSON-normalises payload. A nil
// payload becomes an empty map.
func NewAuditEvent(at time.Time, kind, actor string, payload map[string]any) (AuditEvent, error) {
	const typ = "audit_event"
	switch {
	case at.IsZero():
		return AuditEvent{}, invalid(typ, "at", "must be set")
	case blank(kind):
		return AuditEvent{}, invalid(typ, "kind", "must not be empty")
	case blank(actor):
		return AuditEvent{}, invalid(typ, "actor", "must not be empty")
	}
	if payload == nil {
		payload = map[string]any{}
	}
	norm, err := normalise(payload)
	if err != nil {
		return AuditEvent{}, invalid(typ, "payload", "not representable as JSON: %v", err)
	}
	return AuditEvent{At: at.UTC(), Kind: kind, Actor: actor, Payload: norm.(map[string]any)}, nil
}
