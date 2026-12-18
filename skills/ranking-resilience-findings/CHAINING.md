# Chaining findings

A chain is two or more Findings that compound: one weakness makes another reachable or worse. Put a chain in one story.

## Contents

- When to chain
- Patterns
- When not to chain

## When to chain

Chain findings when a Fact links their resources (a security group id listed on a database, a role attached to a workload, a bucket named in a policy) and exploiting one makes the other easier or more damaging. Cite the linking Fact in the story.

## Patterns

| Pattern | Findings | Story headline shape |
|---|---|---|
| Open door to data | security group open to the world + database using that group | "Database reachable from the internet" |
| Exposed with no recovery | public or unencrypted resource + no backups on the same resource | "Exposed data with no restore point" |
| Over-trusted workload | wildcard IAM role + workload that runs untrusted input | "Compromise of one pod owns the account" |
| Single point of failure | single replica or single AZ + no autoscaling or standby | "One failure takes the service down" |

Cite the facts of every chained finding, at least one per finding.

## When not to chain

- Same check firing on many resources with no link between them: one story per resource, or one story naming the count, but not a chain.
- Findings in different environments with no shared resource.
- Findings that only share a team or an account.

A finding never appears in two stories. If it fits two chains, put it in the chain with the larger blast radius.
