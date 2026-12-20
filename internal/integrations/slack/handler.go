package slack

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	slackapi "github.com/slack-go/slack"

	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	// maxReasonRunes caps what a Slack user can write into the kill switch and audit log.
	maxReasonRunes = 200
	// maxIDRunes caps ids taken from Slack payloads.
	maxIDRunes = 100
	// ApprovalReply is the only answer an approval click ever gets.
	ApprovalReply = "Approvals are recorded but experiments are disabled until v0.2"

	helpText = "Try `/timmy status` or `/timmy grounded [reason]`. Timmy can only be let out again from the CLI (`timmy ungrounded`)."
)

// Store is the memory a Handler reads and appends audit events to. *memory.Store satisfies it.
type Store interface {
	ScanSource
	Audit(contracts.AuditEvent) error
	Close() error
}

// GroundSwitch is the kill switch as Slack sees it: it can be read and
// engaged, and deliberately not released. killswitch.Switch satisfies it.
type GroundSwitch interface {
	Status() killswitch.State
	Engage(reason, by string, at time.Time) error
}

// Handler answers slash commands and interactions. It executes nothing: the
// strongest thing it can do is engage the kill switch.
type Handler struct {
	// Open opens the memory store; the handler closes it after each request.
	Open   func(ctx context.Context) (Store, error)
	API    API
	Switch GroundSwitch
	Clock  contracts.Clock
	Level  contracts.Level
}

// Reply is the answer to a slash command.
type Reply struct {
	Text string
	// InChannel shows the answer to everyone; otherwise only the asker sees it.
	InChannel bool
}

// firstWord splits text at its first whitespace.
func firstWord(text string) (word, rest string) {
	text = strings.TrimSpace(text)
	i := strings.IndexFunc(text, unicode.IsSpace)
	if i < 0 {
		return text, ""
	}
	return text[:i], text[i:]
}

// quote makes untrusted text safe to show inside backticks in Slack.
func quote(s string, n int) string {
	return strings.ReplaceAll(escape(clean(s, n)), "`", "'")
}

func slackUser(id string) string {
	if id = clean(id, maxIDRunes); id == "" {
		return "unknown"
	}
	return id
}

// Command answers `/timmy <text>`.
func (h Handler) Command(ctx context.Context, c slackapi.SlashCommand) Reply {
	verb, rest := firstWord(c.Text)
	switch strings.ToLower(verb) {
	case "", "help":
		return Reply{Text: helpText}
	case "status":
		return Reply{Text: h.status(ctx)}
	case "grounded":
		return h.ground(ctx, c, rest)
	case "ungrounded":
		return Reply{Text: "Nobody gets to let Timmy out from Slack, on purpose. Run `timmy ungrounded` from the CLI."}
	default:
		return Reply{Text: fmt.Sprintf("I don't know `%s`. %s", quote(verb, 40), helpText)}
	}
}

func (h Handler) status(ctx context.Context) string {
	var b strings.Builder
	if st := h.Switch.Status(); st.Grounded {
		b.WriteString("Grounded: yes")
		if st.Reason != "" {
			fmt.Fprintf(&b, " - %s", escape(clean(st.Reason, maxReasonRunes)))
		}
		if st.By != "" {
			fmt.Fprintf(&b, " (by %s)", escape(clean(st.By, maxIDRunes)))
		}
	} else {
		b.WriteString("Grounded: no")
	}
	fmt.Fprintf(&b, "\nLevel: %d (%s)\n", int(h.Level), h.Level)
	store, err := h.Open(ctx)
	if err != nil {
		return b.String() + "Last scan: memory is unavailable."
	}
	defer func() { _ = store.Close() }()
	s, err := loadSummary(ctx, store)
	switch {
	case errors.Is(err, memory.ErrNoScans):
		b.WriteString("No scan yet. Run `timmy scan`.")
	case err != nil:
		b.WriteString("Last scan: memory is unavailable.")
	default:
		fmt.Fprintf(&b, "Last scan: scan %d, %s: Grade %s (%d/100), %s (%s)", s.ScanID, s.At.UTC().Format("2006-01-02 15:04 UTC"), s.Grade, s.Score, plural(s.Findings, "finding"), severityLine(s.Counts))
	}
	return b.String()
}

func (h Handler) ground(ctx context.Context, c slackapi.SlashCommand, rest string) Reply {
	if st := h.Switch.Status(); st.Grounded {
		return Reply{Text: "Timmy is already grounded. " + escape(clean(st.Message(), 300))}
	}
	reason := clean(rest, maxReasonRunes)
	if reason == "" {
		reason = "grounded from Slack"
	}
	user := slackUser(c.UserID)
	actor := "slack:" + user
	at := h.Clock.Now()
	if err := h.Switch.Engage(reason, actor, at); err != nil {
		return Reply{Text: "I could not ground Timmy (the kill switch could not be written). Run `timmy grounded` from the CLI."}
	}
	text := "Timmy is grounded. Nothing runs until `timmy ungrounded` is run from the CLI."
	err := h.audit(ctx, at, "killswitch.engaged", actor, map[string]any{
		"reason": reason, "source": "slack", "slack_user": user, "channel": clean(c.ChannelID, maxIDRunes),
	})
	if err != nil {
		text += " The audit event could not be recorded."
	}
	return Reply{Text: text, InChannel: true}
}

// audit appends one event to the memory audit log.
func (h Handler) audit(ctx context.Context, at time.Time, kind, actor string, payload map[string]any) error {
	store, err := h.Open(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	e, _ := contracts.NewAuditEvent(at, kind, actor, payload) // the arguments are always valid; the store would reject a bad event anyway
	return store.Audit(e)
}

// Interaction handles a Block Kit interaction. An approval click appends an
// audit event and answers with ApprovalReply; nothing is executed. While
// Timmy is grounded nothing is recorded.
func (h Handler) Interaction(ctx context.Context, cb slackapi.InteractionCallback) error {
	if cb.Type != slackapi.InteractionTypeBlockActions {
		return nil
	}
	thread := cb.Container.ThreadTs
	if thread == "" {
		thread = cb.Container.MessageTs
	}
	for _, a := range cb.ActionCallback.BlockActions {
		if a.ActionID != ApproveActionID {
			continue
		}
		if err := h.approve(ctx, cb, a.Value, thread); err != nil {
			return err
		}
	}
	return nil
}

func (h Handler) approve(ctx context.Context, cb slackapi.InteractionCallback, value, thread string) error {
	reply := func(text string) error {
		_, _, err := h.API.PostMessageContext(ctx, cb.Channel.ID, slackapi.MsgOptionTS(thread), slackapi.MsgOptionText(text, false))
		return err
	}
	id := clean(value, maxIDRunes)
	if id == "" {
		return errors.New("approval without a request id")
	}
	if st := h.Switch.Status(); st.Grounded {
		return reply("Timmy is grounded, so nothing was recorded.")
	}
	user := slackUser(cb.User.ID)
	err := h.audit(ctx, h.Clock.Now(), "experiment.approval_recorded", "slack:"+user, map[string]any{
		"request_id": id, "slack_user": user, "channel": clean(cb.Channel.ID, maxIDRunes),
		"message_ts": clean(cb.Container.MessageTs, maxIDRunes), "level": int(h.Level),
	})
	if err != nil {
		return fmt.Errorf("recording the approval: %w", err)
	}
	return reply(ApprovalReply)
}
