# Security policy

Timmy reads infrastructure metadata and talks to LLMs, so we take security reports seriously.

## Reporting a vulnerability

Please do not open a public issue. Use GitHub's private vulnerability reporting ("Report a vulnerability" on the Security tab). We aim to acknowledge within 3 working days.

## Scope highlights

- Anything that lets Timmy mutate cloud or cluster state in v0.1 (it must be read-only).
- Prompt injection that changes a policy decision or causes Timmy to act on LLM free text.
- Leaks of credentials, tokens, or resource data to unintended destinations.
- Bypasses of the kill switch (`timmy grounded`) or the append-only audit log.

See docs/SAFETY.md for the threat model.
