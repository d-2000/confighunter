# ConfigHunter v1.0 roadmap

## P0 — Foundation
- [x] Repository structure, Go entry points, configuration, logging, PostgreSQL connection, health/readiness endpoints.
- [x] Initial schema and security/development notes.
- [ ] Verify clean build, tests, migration idempotency, and container build in CI for the current feature branch.

## P1 — Domain model
- [x] Initial source/config/version/probe/job schema and migration runner.
- [x] Source snapshots, config versions, encrypted payloads, and durable job lifecycle foundation.
- [ ] Complete repository interfaces and integration tests for all domain operations.

## P2 — Discovery and collection
- [x] Candidate normalization and safe URL validation.
- [x] Source registration/deduplication repository and filtered listing/status operations.
- [x] Rate-limited collector and content snapshots.
- [ ] GitHub discovery provider.
- [ ] Telegram allowlisted channel ingestion; automated public-channel discovery remains blocked on a supported access-method decision.
- [ ] Web discovery adapter and source bulk preview/confirmation workflow.

## P3 — Parsing and deduplication
- [x] URI-line parsing for the currently supported schemes.
- [x] Base64-wrapped text subscription parsing and VMess Base64 JSON parsing.
- [x] Batch preview counts for accepted, duplicate, and rejected entries.
- [x] SHA-256 canonical fingerprints and fragment/VMess remark normalization.
- [ ] Broader Xray/sing-box JSON and subscription-format coverage with protocol-specific fixtures.
- [ ] Canonicalization versioning policy and comprehensive regression corpus.

## P3.5 — Config Manager foundation
- [x] Additive schema for display name, notes, tags, and private/curated/public visibility.
- [x] Transactional manual-import service reusing the existing encryption envelope.
- [ ] Config list/detail/edit/status/metadata APIs.
- [ ] Admin authentication and authorization before any management endpoint is exposed.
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
