package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	slackapi "github.com/slack-go/slack"
	"github.com/slack-go/slack/socketmode"
)

// fakeSocketMode is a Slack Socket Mode endpoint: apps.connections.open hands
// out a WebSocket URL, and the WebSocket sends hello, then each envelope in
// turn, waiting for its acknowledgement.
type fakeSocketMode struct {
	srv       *httptest.Server
	envelopes []string
	// openErr makes apps.connections.open fail with this Slack error.
	openErr string
	appAuth string
	acks    chan json.RawMessage
}

func newFakeSocketMode(t *testing.T, envelopes ...string) *fakeSocketMode {
	t.Helper()
	f := &fakeSocketMode{envelopes: envelopes, acks: make(chan json.RawMessage, len(envelopes))}
	mux := http.NewServeMux()
	mux.HandleFunc("/apps.connections.open", func(w http.ResponseWriter, r *http.Request) {
		f.appAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		if f.openErr != "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": f.openErr})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "url": "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/ws"})
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.WriteJSON(map[string]any{"type": "hello", "num_connections": 1})
		for _, e := range f.envelopes {
			if err := conn.WriteMessage(websocket.TextMessage, []byte(e)); err != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, ack, err := conn.ReadMessage()
			if err != nil {
				return
			}
			f.acks <- ack
		}
		for { // hold the connection until the client leaves
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSocketMode) client() *socketmode.Client {
	return socketmode.New(slackapi.New("xoxb-test-token", slackapi.OptionAppLevelToken("xapp-test-token"), slackapi.OptionAPIURL(f.srv.URL+"/")))
}

func (f *fakeSocketMode) ack(t *testing.T) map[string]any {
	t.Helper()
	select {
	case raw := <-f.acks:
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no acknowledgement from the client")
		return nil
	}
}

func envelope(id, typ string, payload any) string {
	b, _ := json.Marshal(map[string]any{"envelope_id": id, "type": typ, "accepts_response_payload": true, "payload": payload})
	return string(b)
}

func TestRunSocketAnswersCommandsAndInteractions(t *testing.T) {
	r := newRig(t)
	fs := newFakeSocketMode(t,
		envelope("e1", "slash_commands", map[string]string{"command": "/timmy", "text": "grounded via socket", "user_id": "U4", "channel_id": "C2"}),
		envelope("e2", "interactive", approval("U7", "exp-1")),
		envelope("e3", "interactive", approval("U7", " ")), // fails: no request id
	)
	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- RunSocket(ctx, fs.client(), r.h, &logs) }()

	a1 := fs.ack(t)
	payload, _ := a1["payload"].(map[string]any)
	if a1["envelope_id"] != "e1" || payload["response_type"] != "in_channel" || !strings.Contains(payload["text"].(string), "grounded") {
		t.Fatalf("ack of the slash command = %v", a1)
	}
	if st := r.sw.Status(); !st.Grounded || st.By != "slack:U4" || st.Reason != "via socket" {
		t.Fatalf("kill switch = %+v", st)
	}

	a2 := fs.ack(t)
	if a2["envelope_id"] != "e2" || a2["payload"] != nil {
		t.Fatalf("ack of the interaction = %v", a2)
	}
	a3 := fs.ack(t)
	if a3["envelope_id"] != "e3" {
		t.Fatalf("ack of the failing interaction = %v, want it acknowledged anyway", a3)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("RunSocket after cancel = %v, want nil", err)
	}
	if fs.appAuth != "Bearer xapp-test-token" {
		t.Errorf("apps.connections.open Authorization = %q, want the app-level token", fs.appAuth)
	}
	// The click happened while Timmy was grounded (e1 ran first): nothing was recorded.
	for _, e := range r.store.events {
		if e.Kind == "experiment.approval_recorded" {
			t.Errorf("approval recorded while grounded: %v", e)
		}
	}
	if !strings.Contains(logs.String(), "interaction failed") || strings.Contains(logs.String(), "xapp-") {
		t.Errorf("log = %q, want the failure and no tokens", logs.String())
	}
}

func TestRunSocketRecordsApprovalsWhenNotGrounded(t *testing.T) {
	r := newRig(t)
	fs := newFakeSocketMode(t, envelope("e1", "interactive", approval("U7", "exp-1")))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- RunSocket(ctx, fs.client(), r.h, &bytes.Buffer{}) }()
	fs.ack(t)
	for deadline := time.Now().Add(5 * time.Second); len(r.slack.all()) == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond) // the interaction is handled after it is acknowledged
	}
	cancel()
	<-done
	if len(r.store.events) != 1 || r.store.events[0].Kind != "experiment.approval_recorded" {
		t.Fatalf("events = %v", r.store.events)
	}
	if calls := r.slack.all(); len(calls) != 1 || calls[0].Form.Get("text") != ApprovalReply {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestRunSocketFailsOnBadAppToken(t *testing.T) {
	fs := newFakeSocketMode(t)
	fs.openErr = "invalid_auth"
	err := RunSocket(context.Background(), fs.client(), newRig(t).h, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "invalid_auth") {
		t.Fatalf("err = %v, want invalid_auth", err)
	}
	if strings.Contains(err.Error(), "xapp-") {
		t.Fatalf("error leaks the app token: %v", err)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestAckFailureIsLogged(t *testing.T) {
	var logs bytes.Buffer
	ack := func(socketmode.Request, ...any) error { return errors.New("write failed") }
	handleSocketEvent(context.Background(), newRig(t).h, ack, &logs, socketmode.Event{
		Type: socketmode.EventTypeSlashCommand, Data: slackapi.SlashCommand{Text: "status"}, Request: &socketmode.Request{EnvelopeID: "e1"},
	})
	if !strings.Contains(logs.String(), "acknowledging e1") {
		t.Fatalf("log = %q", logs.String())
	}
	// A broken log writer must not matter.
	handleSocketEvent(context.Background(), newRig(t).h, ack, failingWriter{}, socketmode.Event{
		Type: socketmode.EventTypeSlashCommand, Data: slackapi.SlashCommand{Text: "status"}, Request: &socketmode.Request{EnvelopeID: "e1"},
	})
}

func TestInteractionAckFailureIsLoggedAndTheClickStillHandled(t *testing.T) {
	r := newRig(t)
	var logs bytes.Buffer
	ack := func(socketmode.Request, ...any) error { return errors.New("write failed") }
	handleSocketEvent(context.Background(), r.h, ack, &logs, socketmode.Event{
		Type: socketmode.EventTypeInteractive, Data: approval("U7", "exp-1"), Request: &socketmode.Request{EnvelopeID: "e9"},
	})
	if !strings.Contains(logs.String(), "acknowledging e9") || len(r.store.events) != 1 {
		t.Fatalf("log = %q, events = %v", logs.String(), r.store.events)
	}
}
