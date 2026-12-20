package slack

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	slackapi "github.com/slack-go/slack"

	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// fakeStore is a Store that keeps audit events in memory.
type fakeStore struct {
	fakeScans
	events   []contracts.AuditEvent
	auditErr error
	closed   bool
}

func (f *fakeStore) Audit(e contracts.AuditEvent) error {
	if f.auditErr != nil {
		return f.auditErr
	}
	f.events = append(f.events, e)
	return nil
}

func (f *fakeStore) Close() error { f.closed = true; return nil }

var now = time.Date(2026, 12, 14, 10, 30, 0, 0, time.UTC)

type rig struct {
	h     Handler
	store *fakeStore
	slack *fakeSlack
	sw    killswitch.Switch
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{store: &fakeStore{}, slack: newFakeSlack(t), sw: killswitch.Switch{Dir: t.TempDir()}}
	r.h = Handler{
		Open:   func(context.Context) (Store, error) { return r.store, nil },
		API:    r.slack.api(),
		Switch: r.sw,
		Clock:  contracts.FixedClock(now),
		Level:  contracts.LevelDare,
	}
	return r
}

func cmdOf(user, text string) slackapi.SlashCommand {
	return slackapi.SlashCommand{Command: "/timmy", UserID: user, ChannelID: "C1", Text: text}
}

func TestCommandHelp(t *testing.T) {
	r := newRig(t)
	for _, text := range []string{"", "help", "  HELP "} {
		got := r.h.Command(context.Background(), cmdOf("U1", text))
		if !strings.Contains(got.Text, "/timmy status") || !strings.Contains(got.Text, "/timmy grounded") || got.InChannel {
			t.Errorf("help for %q = %+v", text, got)
		}
	}
	got := r.h.Command(context.Background(), cmdOf("U1", "frobnicate"))
	if !strings.HasPrefix(got.Text, "I don't know `frobnicate`") || !strings.Contains(got.Text, "/timmy status") {
		t.Errorf("unknown command reply = %q", got.Text)
	}
	if got := r.h.Command(context.Background(), cmdOf("U1", "<!channel> x")); strings.Contains(got.Text, "<!channel>") {
		t.Errorf("unknown command echoes a mention: %q", got.Text)
	}
}

func TestCommandUngroundedPointsAtCLI(t *testing.T) {
	r := newRig(t)
	if err := r.sw.Engage("because", "user:me", now); err != nil {
		t.Fatal(err)
	}
	got := r.h.Command(context.Background(), cmdOf("U1", "ungrounded"))
	if !strings.Contains(got.Text, "`timmy ungrounded`") || !strings.Contains(got.Text, "CLI") {
		t.Errorf("reply = %q, want a pointer to the CLI", got.Text)
	}
	if !r.sw.Status().Grounded {
		t.Fatal("Slack released the kill switch")
	}
	if len(r.store.events) != 0 {
		t.Fatalf("audit events %v, want none", r.store.events)
	}
}

func TestCommandGrounded(t *testing.T) {
	r := newRig(t)
	got := r.h.Command(context.Background(), cmdOf("U123", "grounded  prod is <!here> on fire\n\x00ok"))
	st := r.sw.Status()
	if !st.Grounded || st.By != "slack:U123" || st.Reason != "prod is <!here> on fire ok" || !st.At.Equal(now) {
		t.Fatalf("kill switch state = %+v", st)
	}
	if !got.InChannel || !strings.Contains(got.Text, "grounded") || !strings.Contains(got.Text, "timmy ungrounded") {
		t.Errorf("reply = %+v", got)
	}
	if strings.Contains(got.Text, "<!here>") {
		t.Errorf("reply echoes a mention: %q", got.Text)
	}
	want := []contracts.AuditEvent{{At: now, Kind: "killswitch.engaged", Actor: "slack:U123", Payload: map[string]any{
		"reason": "prod is <!here> on fire ok", "source": "slack", "slack_user": "U123", "channel": "C1",
	}}}
	if diff := cmp.Diff(want, r.store.events); diff != "" {
		t.Fatalf("audit (-want +got):\n%s", diff)
	}
	if !r.store.closed {
		t.Error("store left open")
	}
}

func TestCommandGroundedCapsAndDefaults(t *testing.T) {
	r := newRig(t)
	r.h.Command(context.Background(), cmdOf("", "grounded "+strings.Repeat("x", 500)))
	st := r.sw.Status()
	if st.By != "slack:unknown" || len([]rune(st.Reason)) != maxReasonRunes+1 {
		t.Fatalf("state = %+v, want an unknown user and a reason capped at %d runes", st, maxReasonRunes)
	}
	r2 := newRig(t)
	r2.h.Command(context.Background(), cmdOf("U1", "grounded"))
	if got := r2.sw.Status().Reason; got != "grounded from Slack" {
		t.Fatalf("default reason = %q", got)
	}
}

func TestCommandGroundedKeepsTheFirstGrounding(t *testing.T) {
	r := newRig(t)
	if err := r.sw.Engage("first", "user:me", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	got := r.h.Command(context.Background(), cmdOf("U1", "grounded second"))
	if st := r.sw.Status(); st.Reason != "first" || st.By != "user:me" {
		t.Fatalf("state overwritten: %+v", st)
	}
	if !strings.Contains(got.Text, "already grounded") || len(r.store.events) != 0 {
		t.Fatalf("reply %q, events %v", got.Text, r.store.events)
	}
}

func TestCommandGroundedFailures(t *testing.T) {
	// The lock file cannot be written: the switch cannot be engaged.
	r := newRig(t)
	r.h.Switch = brokenSwitch{r.sw}
	got := r.h.Command(context.Background(), cmdOf("U1", "grounded"))
	if !strings.Contains(got.Text, "could not ground") || len(r.store.events) != 0 {
		t.Errorf("reply %q events %v, want a failure and no audit", got.Text, r.store.events)
	}

	// The audit store cannot be opened: still grounded, and honest about it.
	r = newRig(t)
	r.h.Open = func(context.Context) (Store, error) { return nil, errors.New("password=hunter2") }
	got = r.h.Command(context.Background(), cmdOf("U1", "grounded"))
	if !r.sw.Status().Grounded || !strings.Contains(got.Text, "audit") || strings.Contains(got.Text, "hunter2") {
		t.Errorf("open failure: grounded=%v reply %q", r.sw.Status().Grounded, got.Text)
	}

	// The audit append fails.
	r = newRig(t)
	r.store.auditErr = errors.New("disk full")
	got = r.h.Command(context.Background(), cmdOf("U1", "grounded"))
	if !r.sw.Status().Grounded || !strings.Contains(got.Text, "audit") {
		t.Errorf("audit failure: grounded=%v reply %q", r.sw.Status().Grounded, got.Text)
	}
}

func TestCommandStatus(t *testing.T) {
	r := newRig(t)
	r.store.scan = memory.Scan{ID: 3, StartedAt: scanStart, Findings: []memory.TrackedFinding{
		tracked("f1", contracts.SeverityHigh, memory.StatusOpen), tracked("f2", contracts.SeverityLow, memory.StatusOpen),
	}}
	got := r.h.Command(context.Background(), cmdOf("U1", "status"))
	for _, want := range []string{"Grounded: no", "Level: 1", "scan 3", "2026-12-14 10:00 UTC", "Grade ", "2 findings (high 1, low 1)"} {
		if !strings.Contains(got.Text, want) {
			t.Errorf("status %q lacks %q", got.Text, want)
		}
	}
	if got.InChannel {
		t.Error("status should be private to the asker")
	}
	if !r.store.closed {
		t.Error("store left open")
	}
}

func TestCommandStatusGrounded(t *testing.T) {
	r := newRig(t)
	r.store.err = memory.ErrNoScans
	if err := r.sw.Engage("so <!here>", "user:me", now); err != nil {
		t.Fatal(err)
	}
	got := r.h.Command(context.Background(), cmdOf("U1", "status"))
	for _, want := range []string{"Grounded: yes", "so &lt;!here&gt;", "user:me", "No scan yet"} {
		if !strings.Contains(got.Text, want) {
			t.Errorf("status %q lacks %q", got.Text, want)
		}
	}
	r2 := newRig(t)
	if err := r2.sw.Engage("", "", now); err != nil {
		t.Fatal(err)
	}
	r2.store.err = memory.ErrNoScans
	if got := r2.h.Command(context.Background(), cmdOf("U1", "status")); !strings.Contains(got.Text, "Grounded: yes\n") {
		t.Errorf("status without a reason = %q", got.Text)
	}
}

func TestCommandStatusMemoryTrouble(t *testing.T) {
	r := newRig(t)
	r.h.Open = func(context.Context) (Store, error) { return nil, errors.New("postgres://u:hunter2@db") }
	got := r.h.Command(context.Background(), cmdOf("U1", "status"))
	if !strings.Contains(got.Text, "Grounded: no") || !strings.Contains(got.Text, "memory is unavailable") || strings.Contains(got.Text, "hunter2") {
		t.Errorf("open failure status = %q", got.Text)
	}
	r = newRig(t)
	r.store.err = errors.New("db exploded")
	if got := r.h.Command(context.Background(), cmdOf("U1", "status")); !strings.Contains(got.Text, "memory is unavailable") {
		t.Errorf("read failure status = %q", got.Text)
	}
}

func approval(user, value string) slackapi.InteractionCallback {
	cb := slackapi.InteractionCallback{Type: slackapi.InteractionTypeBlockActions}
	cb.User.ID = user
	cb.Channel.ID = "C1"
	cb.Container = slackapi.Container{MessageTs: "1700000000.5", ThreadTs: "1700000000.1"}
	cb.ActionCallback.BlockActions = []*slackapi.BlockAction{{ActionID: ApproveActionID, Value: value}}
	return cb
}

func TestInteractionApprovalOnlyRecords(t *testing.T) {
	r := newRig(t)
	if err := r.h.Interaction(context.Background(), approval("U7", "exp-1")); err != nil {
		t.Fatal(err)
	}
	want := []contracts.AuditEvent{{At: now, Kind: "experiment.approval_recorded", Actor: "slack:U7", Payload: map[string]any{
		"request_id": "exp-1", "slack_user": "U7", "channel": "C1", "message_ts": "1700000000.5", "level": float64(1),
	}}}
	if diff := cmp.Diff(want, r.store.events); diff != "" {
		t.Fatalf("audit (-want +got):\n%s", diff)
	}
	calls := r.slack.all()
	if len(calls) != 1 || calls[0].Method != "chat.postMessage" {
		t.Fatalf("API calls = %+v, want exactly one message", calls)
	}
	c := calls[0]
	if c.Form.Get("text") != "Approvals are recorded but experiments are disabled until v0.2" || c.Form.Get("channel") != "C1" || c.Form.Get("thread_ts") != "1700000000.1" {
		t.Fatalf("reply = %v", c.Form)
	}
	if !r.store.closed {
		t.Error("store left open")
	}
}

func TestInteractionRepliesInTheMessageThread(t *testing.T) {
	r := newRig(t)
	cb := approval("U7", "exp-1")
	cb.Container.ThreadTs = ""
	if err := r.h.Interaction(context.Background(), cb); err != nil {
		t.Fatal(err)
	}
	if got := r.slack.all()[0].Form.Get("thread_ts"); got != "1700000000.5" {
		t.Fatalf("thread_ts = %q, want the clicked message", got)
	}
}

func TestInteractionIgnoresOtherEvents(t *testing.T) {
	r := newRig(t)
	other := approval("U7", "exp-1")
	other.Type = slackapi.InteractionTypeViewSubmission
	wrongAction := approval("U7", "exp-1")
	wrongAction.ActionCallback.BlockActions[0].ActionID = "something_else"
	for _, cb := range []slackapi.InteractionCallback{other, wrongAction} {
		if err := r.h.Interaction(context.Background(), cb); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.store.events) != 0 || len(r.slack.all()) != 0 {
		t.Fatalf("events %v calls %v, want nothing", r.store.events, r.slack.all())
	}
}

func TestInteractionRefusesWhileGrounded(t *testing.T) {
	r := newRig(t)
	if err := r.sw.Engage("stop", "user:me", now); err != nil {
		t.Fatal(err)
	}
	if err := r.h.Interaction(context.Background(), approval("U7", "exp-1")); err != nil {
		t.Fatal(err)
	}
	if len(r.store.events) != 0 {
		t.Fatalf("audit events %v while grounded", r.store.events)
	}
	calls := r.slack.all()
	if len(calls) != 1 || !strings.Contains(calls[0].Form.Get("text"), "grounded") {
		t.Fatalf("calls = %+v, want a grounded notice", calls)
	}
}

func TestInteractionErrors(t *testing.T) {
	r := newRig(t)
	if err := r.h.Interaction(context.Background(), approval("U7", " \x00 ")); err == nil || !strings.Contains(err.Error(), "request id") {
		t.Errorf("empty value: err = %v", err)
	}
	r = newRig(t)
	r.h.Open = func(context.Context) (Store, error) { return nil, errors.New("nope") }
	if err := r.h.Interaction(context.Background(), approval("U7", "exp-1")); err == nil || len(r.slack.all()) != 0 {
		t.Errorf("open failure: err = %v, calls = %v", err, r.slack.all())
	}
	r = newRig(t)
	r.store.auditErr = errors.New("disk full")
	if err := r.h.Interaction(context.Background(), approval("U7", "exp-1")); err == nil || len(r.slack.all()) != 0 {
		t.Errorf("audit failure: err = %v, want an error and no reply claiming it was recorded", err)
	}
	r = newRig(t)
	r.slack.fail = "channel_not_found"
	if err := r.h.Interaction(context.Background(), approval("U7", "exp-1")); err == nil || len(r.store.events) != 1 {
		t.Errorf("reply failure: err = %v, events = %d", err, len(r.store.events))
	}
	r = newRig(t)
	r.slack.fail = "ratelimited"
	_ = r.sw.Engage("x", "y", now)
	if err := r.h.Interaction(context.Background(), approval("U7", "exp-1")); err == nil {
		t.Error("grounded notice failure not reported")
	}
}

func TestInteractionUserlessCallbackIsRecordedAsUnknown(t *testing.T) {
	r := newRig(t)
	if err := r.h.Interaction(context.Background(), approval("", "exp-1")); err != nil {
		t.Fatal(err)
	}
	if got := r.store.events[0].Actor; got != "slack:unknown" {
		t.Fatalf("actor = %q", got)
	}
}

// brokenSwitch reads the real kill switch but cannot engage it.
type brokenSwitch struct{ killswitch.Switch }

func (brokenSwitch) Engage(string, string, time.Time) error {
	return errors.New("read-only file system")
}
