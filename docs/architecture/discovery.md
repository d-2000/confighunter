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

### Literal IP destination policy

The current literal-address policy is conservative and intentionally narrower than a generic globally-routable check:

- IPv4 rejects this-network, private, shared/CGNAT, loopback, link-local (including common cloud metadata addresses), documentation, benchmarking, multicast, reserved, and limited-broadcast ranges.
- IPv6 accepts only the currently allocated global-unicast block (2000::/3) and rejects local-use, link-local, multicast, documentation, transition, and special-purpose ranges.
- IPv4-mapped IPv6 addresses are unmapped before policy evaluation. IPv6 zone identifiers are rejected.
- Special-purpose registry blocks are denied as a whole even if a narrow exception exists inside a block. This favors safety over reachability.

This policy applies only to literal IP addresses in candidate URLs. It is not a substitute for safe fetching.

## Collector security requirements — mandatory before any fetch

Before any fetch is implemented, the collector must also enforce:

- DNS resolution checks for every A/AAAA result; reject the request if any answer is not allowed by the same destination policy.
- Resolve and validate at connection time, then pin the approved IP in the dial operation. Do not validate DNS and subsequently let the HTTP client resolve the hostname again.
- Revalidate every redirect URL and its DNS answers; use a small redirect limit and reject HTTPS-to-HTTP downgrade.
- HTTPS-only transport, bounded connect/TLS/header/total timeouts, response size caps, and bounded decompression.
- Disable environment-derived proxies unless an explicitly reviewed proxy configuration is supplied.
- Provider-specific host allowlists where feasible and per-host rate limits.
- No cookies, browser sessions, arbitrary headers from source content, or execution of scripts/configuration payloads.

DNS/IP checks must be repeated at connection time to mitigate DNS rebinding. A preflight validation at discovery time is not sufficient. Unit tests for the IP policy do not prove the collector is safe; mocked resolver/dialer/redirect integration tests are required.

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
