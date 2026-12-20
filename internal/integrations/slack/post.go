package slack

import (
	"context"
	"fmt"

	slackapi "github.com/slack-go/slack"
)

// ApproveActionID is the action id of the level-1 approval button.
const ApproveActionID = "timmy_approve"

// maxSectionRunes keeps text well under Slack's 3000-character section limit.
const maxSectionRunes = 2000

// API is the part of the Slack Web API Timmy uses. *slack.Client satisfies it.
type API interface {
	PostMessageContext(ctx context.Context, channelID string, options ...slackapi.MsgOption) (string, string, error)
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func section(text string) slackapi.Block {
	return slackapi.NewSectionBlock(slackapi.NewTextBlockObject(slackapi.MarkdownType, text, false, false), nil, nil)
}

// Post sends the summary to channel, then the top stories and the draft
// approval buttons as replies in its thread. It returns the summary's
// timestamp.
func Post(ctx context.Context, api API, channel string, s Summary) (string, error) {
	text := fmt.Sprintf("Timmy scanned your stuff (scan %d): Grade %s (%d/100), %s (%s)",
		s.ScanID, s.Grade, s.Score, plural(s.Findings, "finding"), severityLine(s.Counts))
	_, ts, err := api.PostMessageContext(ctx, channel,
		slackapi.MsgOptionText(text, false),
		slackapi.MsgOptionBlocks(
			section(fmt.Sprintf("*Grade %s* (%d/100)", s.Grade, s.Score)),
			section(fmt.Sprintf("%s: %s\n%s, scan %d, %s", plural(s.Findings, "finding"), severityLine(s.Counts), plural(s.Facts, "fact"), s.ScanID, s.At.UTC().Format("2006-01-02 15:04 UTC"))),
		))
	if err != nil {
		return "", fmt.Errorf("posting the summary: %w", err)
	}
	for _, st := range s.Stories {
		body := fmt.Sprintf("*%d. %s*\n%s", st.Rank, escape(clean(st.Headline, 200)), escape(clean(st.Narrative, maxSectionRunes)))
		if _, _, err := api.PostMessageContext(ctx, channel, slackapi.MsgOptionTS(ts), slackapi.MsgOptionText(body, false), slackapi.MsgOptionBlocks(section(body))); err != nil {
			return "", fmt.Errorf("posting a story: %w", err)
		}
	}
	for _, d := range s.Drafts {
		r := d.Request
		body := fmt.Sprintf("Draft experiment `%s` for finding `%s`: %s in %s.\n_%s_", escape(r.ID), escape(r.FindingID), escape(r.Action), escape(r.Environment), escape(clean(r.Hypothesis, maxSectionRunes)))
		button := slackapi.NewButtonBlockElement(ApproveActionID, r.ID, slackapi.NewTextBlockObject(slackapi.PlainTextType, "Approve (level 1)", false, false))
		if _, _, err := api.PostMessageContext(ctx, channel, slackapi.MsgOptionTS(ts), slackapi.MsgOptionText(body, false),
			slackapi.MsgOptionBlocks(section(body), slackapi.NewActionBlock("approve-"+r.ID, button))); err != nil {
			return "", fmt.Errorf("posting a draft: %w", err)
		}
	}
	return ts, nil
}
