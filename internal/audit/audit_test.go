package audit

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func ev(t *testing.T, kind string) contracts.AuditEvent {
	t.Helper()
	e, err := contracts.NewAuditEvent(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), kind, "timmy", nil)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestDiscardAcceptsEverything(t *testing.T) {
	var s Sink = Discard{}
	if err := s.Audit(ev(t, "scan.started")); err != nil {
		t.Fatal(err)
	}
}

func TestRecorderKeepsOrderAndReturnsCopies(t *testing.T) {
	r := &Recorder{}
	var s Sink = r
	_ = s.Audit(ev(t, "scan.started"))
	_ = s.Audit(ev(t, "finding"))
	if diff := cmp.Diff([]string{"scan.started", "finding"}, r.Kinds()); diff != "" {
		t.Fatalf("kinds (-want +got):\n%s", diff)
	}
	got := r.Events()
	got[0].Kind = "tampered"
	if r.Events()[0].Kind != "scan.started" {
		t.Fatal("Events must return a copy")
	}
}

func TestRecorderIsConcurrencySafe(t *testing.T) {
	r := &Recorder{}
	e := ev(t, "llm.call")
	done := make(chan struct{})
	for range 20 {
		go func() { _ = r.Audit(e); _ = r.Events(); done <- struct{}{} }()
	}
	for range 20 {
		<-done
	}
	if len(r.Events()) != 20 {
		t.Fatalf("got %d events", len(r.Events()))
	}
}
