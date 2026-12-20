// Package slack is Timmy's Slack app: it posts the summary of the last scan
// with the top stories as thread replies, answers `/timmy grounded` and
// `/timmy status`, and records level-1 approval clicks.
//
// It never executes anything. Approval buttons only append an audit event, and
// there is deliberately no way to release the kill switch from Slack. Text that
// users type in Slack is untrusted data: it is length-capped, stripped of
// control characters and only ever used as an audit reason.
//
// Tokens come from the environment only (SLACK_BOT_TOKEN, SLACK_SIGNING_SECRET,
// SLACK_APP_TOKEN) and are never logged or echoed in errors.
package slack
