# Timmy in Slack

Timmy can post his scan summary to a channel, answer `/timmy status` and `/timmy grounded`, and record level-1 approval clicks. He never executes anything from Slack: approvals are audit events only, and **nobody can let Timmy out of the kill switch from Slack** (use `timmy ungrounded` on the CLI).

## Configure

```yaml
# timmy.yaml
slack:
  enabled: true
  channel: C0123456789   # channel id that `timmy slack post` writes to
  socket_mode: false     # true: connect out to Slack instead of listening for HTTP
```

Tokens come from the **environment only**. They are never read from `timmy.yaml`, logged, or echoed in errors.

| Variable | Needed for |
|---|---|
| `SLACK_BOT_TOKEN` (`xoxb-…`) | `post` and `serve` |
| `SLACK_SIGNING_SECRET` | `serve` over HTTP (verifies every request) |
| `SLACK_APP_TOKEN` (`xapp-…`, scope `connections:write`) | `serve` in Socket Mode |
| `TIMMY_SLACK_API_URL` | **Tests only.** Points Timmy at a fake Slack API (for example an `httptest` server). Leave unset. |

Slack app scopes: `chat:write`, `commands`; a slash command `/timmy`; interactivity enabled. For HTTP mode set the request URLs to `https://<host>/slack/commands` and `https://<host>/slack/interactivity`.

## Commands

- `timmy slack post` posts the last scan (read from memory, like `timmy report`) to `slack.channel`: a summary (grade, findings by severity), then the top five stories as thread replies, then one reply per experiment draft with an **Approve (level 1)** button. Run `timmy scan` first.
- `timmy slack serve` answers Slack. HTTP mode listens on `--listen` (default `127.0.0.1:3000`; put TLS in front of it) and verifies `X-Slack-Signature`; requests older or newer than five minutes are rejected. Socket Mode (`slack.socket_mode: true`) needs no inbound port.

Both refuse with a usage error (exit 2) when `slack.enabled` is false or a token is missing, and exit 3 while Timmy is grounded.

## In Slack

| You type / click | What happens |
|---|---|
| `/timmy status` | Grounded state, level, and the last scan's grade and counts (only you see it). |
| `/timmy grounded [reason]` | Engages the kill switch as `slack:<user id>` and audits `killswitch.engaged`. Already grounded: nothing changes. |
| `/timmy ungrounded` | Replies that it must be done from the CLI. |
| Approve button | Appends an `experiment.approval_recorded` audit event (Slack user, request id, channel) and replies "Approvals are recorded but experiments are disabled until v0.2". Nothing is executed. While grounded nothing is recorded. |

Text typed in Slack is untrusted: it is stripped of control characters, length-capped (reasons: 200 characters) and only used as the kill-switch/audit reason. Text Timmy posts is escaped so `<!channel>` and `<@U…>` never ping anyone.

## Testing

Unit tests use `httptest` fakes of the Slack Web API (`slack.OptionAPIURL`) and a fake Socket Mode WebSocket; integration tests drive the real binary against the same fakes via `TIMMY_SLACK_API_URL`.
