package slack

import (
	"context"
	"fmt"
	"io"

	slackapi "github.com/slack-go/slack"
	"github.com/slack-go/slack/socketmode"
)

// RunSocket connects to Slack in Socket Mode and answers slash commands and
// interactions with h until ctx ends (a clean stop returns nil). Failures to
// handle one event are written to logw and never stop the loop. logw never
// receives tokens: the errors written are Timmy's own and Slack's error codes.
//
// This is a thin adapter: all behaviour lives in Handler, which the HTTP
// endpoints use too.
func RunSocket(ctx context.Context, sm *socketmode.Client, h Handler, logw io.Writer) error {
	errc := make(chan error, 1)
	go func() { errc <- sm.RunContext(ctx) }()
	for {
		select {
		case evt := <-sm.Events:
			handleSocketEvent(ctx, h, sm.Ack, logw, evt)
		case err := <-errc:
			if ctx.Err() != nil {
				return nil //nolint:nilerr // a stop requested through ctx is not a failure
			}
			return fmt.Errorf("socket mode: %w", err)
		}
	}
}

// handleSocketEvent answers one Socket Mode event. Slash commands are answered
// in the acknowledgement; interactions are acknowledged first, because Slack
// wants the ack within three seconds, and handled afterwards. Other events
// (hello, connecting, ...) are ignored.
func handleSocketEvent(ctx context.Context, h Handler, ack func(socketmode.Request, ...any) error, logw io.Writer, evt socketmode.Event) {
	logf := func(format string, args ...any) { fmt.Fprintf(logw, format+"\n", args...) }
	switch d := evt.Data.(type) {
	case slackapi.SlashCommand:
		reply := h.Command(ctx, d)
		if err := ack(*evt.Request, replyPayload(reply)); err != nil {
			logf("acknowledging %s: %v", evt.Request.EnvelopeID, err)
		}
	case slackapi.InteractionCallback:
		if err := ack(*evt.Request); err != nil {
			logf("acknowledging %s: %v", evt.Request.EnvelopeID, err)
		}
		if err := h.Interaction(ctx, d); err != nil {
			logf("interaction failed: %v", err)
		}
	}
}

// replyPayload is the JSON a slash command answer takes in Slack.
func replyPayload(r Reply) map[string]string {
	kind := "ephemeral"
	if r.InChannel {
		kind = "in_channel"
	}
	return map[string]string{"response_type": kind, "text": r.Text}
}
