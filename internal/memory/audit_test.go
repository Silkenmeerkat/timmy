package memory

import (
	"context"
	"reflect"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var _ audit.Sink = (*Store)(nil)

func mustEvent(t *testing.T, at time.Time, kind string, payload map[string]any) contracts.AuditEvent {
	t.Helper()
	e, err := contracts.NewAuditEvent(at, kind, "timmy", payload)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestAuditRoundTripPreservesOrderAndPayload(t *testing.T) {
	s, _ := newTestStore(t)
	want := []contracts.AuditEvent{
		mustEvent(t, t0, "scan.started", nil),
		mustEvent(t, t0.Add(time.Second), "llm.call", map[string]any{"model": "qwen", "tokens": 12, "nested": map[string]any{"ok": true}, "list": []any{"a", "b"}}),
		mustEvent(t, t0.Add(time.Second), "policy.decision", map[string]any{"allowed": false}),
	}
	for _, e := range want {
		if err := s.Audit(e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.AuditLog().Events(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("events (-want +got):\n%s", diff)
	}
}

func TestAuditRejectsInvalidEvents(t *testing.T) {
	s, _ := newTestStore(t)
	tests := map[string]contracts.AuditEvent{
		"zero time":     {Kind: "k", Actor: "a"},
		"empty kind":    {At: t0, Actor: "a"},
		"empty actor":   {At: t0, Kind: "k"},
		"bad payload":   {At: t0, Kind: "k", Actor: "a", Payload: map[string]any{"c": make(chan int)}},
	}
	for name, e := range tests {
		t.Run(name, func(t *testing.T) {
			if err := s.Audit(e); err == nil {
				t.Fatal("expected error")
			}
		})
	}
	got, _ := s.AuditLog().Events(context.Background())
	if len(got) != 0 {
		t.Fatalf("invalid events were stored: %v", got)
	}
}

func TestAuditEventsCorruptPayloadIsReported(t *testing.T) {
	s, _ := newTestStore(t)
	if _, err := s.db.Exec(`INSERT INTO audit_events (id, at, kind, actor, payload) VALUES (1, 1, 'k', 'a', 'not json')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuditLog().Events(context.Background()); err == nil {
		t.Fatal("expected decode error")
	}
}

// Safety rule 8: the audit repository has no update or delete methods.
func TestAuditLogMethodSetIsAppendOnly(t *testing.T) {
	typ := reflect.TypeFor[*AuditLog]()
	var got []string
	for m := range typ.Methods() {
		got = append(got, m.Name)
	}
	slices.Sort(got)
	if diff := cmp.Diff([]string{"Append", "Events"}, got); diff != "" {
		t.Fatalf("AuditLog method set changed (-want +got):\n%s\nAudit logs are append-only: do not add mutating methods.", diff)
	}
	forbidden := regexp.MustCompile(`(?i)update|delete|remove|purge|truncate|set|replace|clear|drop`)
	for _, name := range got {
		if forbidden.MatchString(name) {
			t.Errorf("AuditLog.%s looks like a mutation", name)
		}
	}
}

var auditMutation = regexp.MustCompile(`(?is)(\bupdate\b|\bdelete\b|\btruncate\b|\bdrop\b|\breplace\b|\bupsert\b|\bon\s+conflict\b|\balter\b)[^;]*\baudit_events\b|\baudit_events\b[^;]*\b(on\s+conflict)\b`)

// Safety rule 8: no statement ever mutates existing rows of audit_events.
func TestNoSQLMutatesAuditEvents(t *testing.T) {
	s, h, _ := newFaultStore(t)
	if err := s.Audit(mustEvent(t, t0, "scan.started", nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuditLog().Events(context.Background()); err != nil {
		t.Fatal(err)
	}
	touching := queriesTouching(h, "audit_events")
	if len(touching) < 3 { // CREATE, INSERT, SELECT
		t.Fatalf("recording driver saw too few audit_events statements: %q", touching)
	}
	for _, q := range h.log() {
		if auditMutation.MatchString(q) && !regexp.MustCompile(`(?i)^\s*create\s+table\s+audit_events`).MatchString(q) {
			t.Errorf("statement mutates audit_events: %s", q)
		}
	}
}

func TestAuditFailuresSurface(t *testing.T) {
	steps := sweepFailures(t, nil, func(s *Store) error { return s.Audit(mustEvent(t, t0, "k", nil)) })
	if steps < 2 {
		t.Fatalf("expected an id lookup and an insert, got %d steps", steps)
	}
	sweepFailures(t, func(s *Store) { _ = s.Audit(mustEvent(t, t0, "k", nil)) }, func(s *Store) error {
		_, err := s.AuditLog().Events(context.Background())
		return err
	})
}

func TestAuditIDsStayUniqueAcrossConcurrentWriters(t *testing.T) {
	s, _ := newTestStore(t)
	done := make(chan error)
	for range 8 {
		go func() { done <- s.Audit(mustEvent(t, t0, "k", nil)) }()
	}
	for range 8 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.AuditLog().Events(context.Background())
	if len(got) != 8 {
		t.Fatalf("stored %d events, want 8", len(got))
	}
}
