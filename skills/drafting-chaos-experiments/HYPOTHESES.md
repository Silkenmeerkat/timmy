# Writing hypotheses

A hypothesis states what should stay true while the fault is injected. It is one line, at most 400 characters, and it can be proven false by a metric Timmy's stop condition or the operator can watch.

## Contents
- Pattern
- Good and bad pairs
- Serious Findings

## Pattern

`When <fault in the catalog action's terms>, <observable signal> <stays or returns> <threshold> within <time up to duration_s>.`

Name one signal (error rate, latency, replica readiness, reconnects). Name one bound. Do not promise anything the catalog action does not exercise.

## Good and bad pairs

| Bad | Why | Good |
|---|---|---|
| The database is resilient. | Not falsifiable. | When the orders database fails over, clients reconnect within 120s. |
| Nothing bad happens when pods die. | No signal, no bound. | When one checkout pod is killed, ready replicas return to 2 within 60s and 5xx stays under 1%. |
| After failover we will restore from the snapshot. | Describes an action outside the catalog. | When the primary fails over to the standby, writes resume within 90s. |
| Latency may go up a bit, lol. | Vague and jokey. | When 200ms of latency is added to payments, checkout p95 stays under 1.5s. |
| Within 10 minutes the service heals. | Longer than duration_s (300). | Within 240s the service heals. |

## Serious Findings

For a Finding marked serious (for example a production database without backups), write plain, sober language. State what counts as failure, including data loss, and do not joke. Never suggest deleting, restoring or testing backups or snapshots: no catalog action does that.
