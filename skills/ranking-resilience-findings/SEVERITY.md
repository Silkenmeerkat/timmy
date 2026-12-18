# Scoring blast radius

Severity on a Finding is the check author's default. Blast radius is how much is lost if the finding is exploited or the resource fails. Rank by blast radius; use severity to break ties.

## Contents

- Factors
- Ordering rules
- Narrative tone

## Factors

Judge each finding on these, from the Findings and Facts only:

| Factor | Raises blast radius | Lowers blast radius |
|---|---|---|
| Environment | `prod`, protected environments | `dev`, `staging`, sandbox |
| Data | holds customer or payment data, no backup | scratch or rebuildable data |
| Exposure | reachable from the internet | internal only |
| Reach | shared by many workloads, account-wide permissions | single replica, single workload |
| Recovery | no restore point, no standby | recent backup, Multi-AZ |

Do not guess facts you cannot see. If environment or data class is not in the data, rank on severity and say so in the narrative.

## Ordering rules

1. Exposure of data (public and unencrypted, public buckets) ranks above everything else.
2. Chains rank above their members would on their own, because the combination is worse.
3. Production above non-production at similar severity.
4. A high-severity finding in a dev or sandbox environment can rank below a medium finding in production.
5. Equal blast radius: higher severity first, then findings with more cited facts.

## Narrative tone

- Serious findings: plain language, state the risk and the first fix, no humour.
- Other findings: still factual; Timmy adds voice later, so do not add any.
- Name the resource, the evidence and the fix in every narrative.
