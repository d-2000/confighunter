# ConfigHunter v1.0 roadmap

## P0 — Foundation (current)
- [x] Repository structure, Go entry points, configuration, logging, PostgreSQL connection, health/readiness endpoints.
- [x] Initial schema and security/development notes.
- [ ] Verify clean build, tests, migration idempotency, and container build in CI.

## P1 — Domain model
- [ ] Finalize source/config/version/probe/job relationships and migration strategy.
- [ ] Implement repository interfaces and integration tests.
- [ ] Add source snapshots and immutable audit-friendly state transitions.

## P2 — Discovery and collection
- [ ] GitHub discovery adapter.
- [ ] Telegram public-source discovery (manual allowlist first, automated discovery later).
- [ ] Web discovery adapter with strict SSRF protections.
- [ ] Rate-limited collector and content snapshots.

## P3 — Parsing and deduplication
- [ ] Protocol-aware parsing for supported Xray and sing-box formats.
- [ ] Canonical fingerprint and version hash.
- [ ] Fixture-driven parser and normalization regression tests.

## P4 — Controlled testing
- [ ] Quick, standard, and deep profiles.
- [ ] Sandboxed Xray and sing-box runners.
- [ ] Controlled HTTP connectivity, latency, reliability, and bounded throughput tests.

## P5 — Scoring
- [ ] Independent configuration and source scores.
- [ ] Confidence, freshness, and region-specific observations.
- [ ] Explicit insufficient-data state.

## P6 — Probe and publishing
- [ ] Outbound-only authenticated Iran probe agent.
- [ ] Typed bounded jobs; no remote shell.
- [ ] Private API and curated public publication profiles.

## P7 — Dashboard and pwbench integration
- [ ] Operational dashboard.
- [ ] Versioned pwbench integration contract and API-key scopes.
- [ ] End-to-end, security, restore, and release regression suite.

Production deployment is a separate, explicitly approved activity and is not part of repository development.
