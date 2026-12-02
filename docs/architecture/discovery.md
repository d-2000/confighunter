# Discovery subsystem — implementation plan

## Scope of the first increment

Discovery identifies candidate source locations; it does not fetch arbitrary content, parse proxy payloads, execute configurations, or publish results. Provider output is untrusted input and must pass canonicalization and security validation before it can be persisted as a Source.

Initial provider order:

1. GitHub public repositories and raw-content links, using GitHub's documented API and conservative request quotas.
2. Telegram public channels, combining an operator-maintained allowlist with discoverable public channel references. No private groups, account scraping, user-session automation, or bypass of platform controls.
3. Web/RSS sources, using an explicit scheme/host policy and bounded responses.
4. Manual source registration through the private API.

## Provider contract

Providers return Candidate values only. They do not receive database handles, credentials, shell access, or unrestricted network clients. A coordinator validates source type, URL scheme, userinfo, port, URL length, and literal IP addresses before persistence. URL canonicalization is deterministic and used for source deduplication.

Before any fetch is implemented, the collector must also enforce:
- DNS resolution checks for every A/AAAA result (reject private, loopback, link-local, multicast, unspecified, and cloud metadata ranges);
- redirect-by-redirect URL and resolved-address validation;
- HTTPS-only transport, bounded connect/header/total timeouts, response size caps;
- provider-specific host allowlists where feasible and per-host rate limits;
- no cookies, browser sessions, arbitrary headers from source content, or execution of scripts/configuration payloads.

DNS/IP checks must be repeated at connection time to mitigate DNS rebinding. A preflight validation at discovery time is not sufficient.

## Persistence and scheduling

A validated candidate is upserted by normalized canonical URL. Re-discovery updates last-seen/provenance and does not create duplicate Source rows. Discovery and fetch are separate jobs with registered job types and bounded payloads. Provider query, page cursor, and requested limit are validated options, never executable commands.

## Operational constraints

- Respect provider terms, public API rules, and rate limits.
- Do not collect private Telegram content or personal data.
- Keep provider tokens optional and outside Git; unauthenticated operation must remain useful within public API quotas.
- Store source snapshot metadata and content hashes, not unbounded raw response bodies.
- Discovery must be observable: provider, query class, duration, candidates found, rejected count, rate-limit response, and next scheduled attempt.

## Next implementation slices

- Add GitHub provider with API pagination, ETag support, and strict result limits.
- Add Telegram public-source registry and manual curation path.
- Add web/RSS provider with SSRF-safe fetcher.
- Add persistence service for Source upsert and source_discovery jobs.
- Add integration tests against mocked HTTP servers; no live crawling in CI.
