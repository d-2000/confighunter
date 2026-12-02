# Security baseline

## Secrets and access

- Never commit credentials, private keys, API tokens, probe enrollment secrets, or production connection strings.
- Store only hashes of API/probe credentials where verification is required.
- Use separate, revocable credentials per probe and consumer.
- Require TLS for all non-local control-plane traffic.

## Untrusted inputs

- Treat source pages, Telegram posts, GitHub content, and imported configurations as untrusted data.
- Never execute scripts or commands supplied by sources or configurations.
- Protect fetchers against SSRF: reject loopback, private, link-local, multicast, reserved, and cloud metadata destinations; re-check every redirect and resolved address.
- Enforce response size, redirect, concurrency, and timeout limits.

## Test isolation

- Run protocol engines as non-root in constrained processes/containers.
- Apply CPU, memory, process, wall-clock, and network limits.
- Permit only explicitly controlled test destinations for HTTP checks.
- Do not provide arbitrary shell execution through probe jobs.

## Operations

- Audit administrative actions and credential lifecycle events.
- Back up PostgreSQL and test restore procedures before production.
- Keep public API output separate from private operational metadata.
- Respect source terms, platform rate limits, and applicable law.
