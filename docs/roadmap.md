# ConfigHunter v1.0 roadmap

## P0 — Foundation
- [x] Repository structure, Go entry points, configuration, logging, PostgreSQL connection, health/readiness endpoints.
- [x] Initial schema and security/development notes.
- [x] Verify clean build, tests, migration idempotency, and container build in CI for the current feature branch.

## P1 — Domain model
- [x] Initial source/config/version/probe/job schema and migration runner.
- [x] Source snapshots, config versions, encrypted payloads, and durable job lifecycle foundation.
- [ ] Complete repository interfaces and integration tests for all domain operations.

## P2 — Discovery and collection
- [x] Candidate normalization and safe URL validation.
- [x] Source registration/deduplication repository and filtered listing/status operations.
- [x] Rate-limited collector and content snapshots.
- [x] GitHub file-URL provider; GitHub blob links are normalized to raw content URLs.
- [x] Web URL-list provider and read-only bulk preview with database duplicate detection.
- [x] Atomic bulk source registration; registration does not automatically enqueue collection.
- [x] Bounded GitHub API repository/tree search; candidate files are still fetched only by the guarded Collector.
- [ ] Telegram Bot API ingestion from explicitly allowlisted channels where the bot is a member.
- [ ] Optional MTProto/TDLib adapter for public channel history using a dedicated service account, subject to explicit approval.

## P3 — Parsing and deduplication
- [x] URI-line parsing for the currently supported schemes.
- [x] Base64-wrapped text subscription parsing and VMess Base64 JSON parsing.
- [x] Batch preview counts for accepted, duplicate, and rejected entries.
- [x] SHA-256 canonical fingerprints and fragment/VMess remark normalization.
- [x] Initial sing-box outbound JSON parsing for VLESS, VMess, Trojan, Shadowsocks, Hysteria2, and TUIC.
- [x] Initial Xray outbound JSON parsing for VLESS, VMess, Trojan, and Shadowsocks.
- [x] Legacy Base64 Shadowsocks URI normalization.
- [x] Canonicalization version 2 for normalized VMess, Xray, and sing-box identities.
- [ ] Broader Xray/sing-box compatibility fixtures and additional subscription formats.
- [ ] Comprehensive regression corpus and cross-version migration/deduplication review.

## P3.5 — Config Manager foundation
- [x] Additive schema for display name, notes, tags, and private/curated/public visibility.
- [x] Transactional manual-import service reusing the existing encryption envelope.
- [x] Database-level duplicate reporting in import preview and import results.
- [ ] Config list/detail/edit/status/metadata APIs.
- [x] Admin authentication schema and tested security primitives: Argon2id password hashes, RFC 6238 TOTP, recovery codes, opaque token digests, and TOTP replay counter.
- [ ] First-admin bootstrap CLI, encrypted TOTP enrollment, login/session/CSRF HTTP flows, persistent rate limiting, and admin authorization middleware.
- [ ] Bulk import preview/confirmation UI and audit integration.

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
