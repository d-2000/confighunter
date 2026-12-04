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
- [x] Telegram Bot API webhook ingestion for explicitly allowlisted channels, update deduplication, and private encrypted config import (initial implementation).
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
- [x] Admin-only Config list/detail/metadata/status APIs with pagination and filters; payloads never exposed.
- [x] Protected bulk import preview/confirmation API with transactional audit records; UI remains pending.

## P3.8 — Administrator authentication
- [x] Administrator, recovery-code, session, bootstrap-token, and login-attempt schema (migration 000006).
- [x] Argon2id password hashing and strict hash validation.
- [x] RFC 6238 TOTP generation/verification and Google Authenticator/Aegis provisioning URI.
- [x] AES-256-GCM encrypted TOTP secret storage using the existing external keyring and admin UUID as associated data.
- [x] One-time bootstrap CLI; interactive password entry with terminal echo disabled.
- [x] One-time bootstrap confirmation, atomic TOTP replay protection, and ten single-use recovery codes.
- [x] Password + TOTP/recovery-code login, opaque database-digest sessions, HttpOnly/SameSite cookies, and logout revocation.
- [x] CSRF token validation, same-origin JSON request checks, and persistent username/IP login throttling.
- [x] Production server keyring requirement and read-only keyring mount; explicit ops-only bootstrap service.
- [x] PostgreSQL integration coverage for one-time bootstrap/setup, TOTP replay, recovery-code single-use, session creation/revocation, CSRF, and persistent login throttling.
- [ ] Concurrent bootstrap/login races, session expiry edge cases, and full security regression review.
- [x] Reusable session authorization middleware with CSRF, same-origin and Fetch Metadata checks.
- [x] Protected Config Manager read/update/import APIs with transactional audit events.
- [x] Protected Source Manager list/detail/create/update/status APIs with pagination, lifecycle validation, and transactional audit events.
- [x] Read-only source batch preview and atomic batch registration APIs with duplicate/rejection reporting.
- [x] Explicit, deduplicated refresh requests for GitHub/Web sources; Telegram and manual sources are rejected until their dedicated ingestion workflows exist.
- [x] Source Manager PostgreSQL integration and HTTP authorization tests pass in CI.
- [x] Normalize GitHub blob URLs on single-source creation and distinguish batch validation from database persistence failures (PR #21 merged).
- [x] Telegram Bot API webhook ingestion for explicitly allowlisted channels (initial implementation).
- [x] Embedded Persian admin web console with login, one-time TOTP setup confirmation, recovery-code display, Source/Config/Telegram management, and job status views.
- [x] Read-only, paginated administrator Job status API; payloads and secrets are never exposed.

## P4 — Controlled testing
- [x] Quick TCP-connect benchmark MVP with DNS/IP safety policy, bounded timeout, encrypted config retrieval, durable queue integration, and metadata-only result storage.
- [ ] Standard/deep profiles, proxy protocol handshake, repeated reliability, jitter, and throughput measurements.
- [x] Define a typed, bounded, fail-closed Xray/sing-box execution contract with no host-process fallback.
- [x] Implement the in-memory egress grant registry and TCP CONNECT relay core with pinned target, revocation, and resource ceilings.
- [x] Add HMAC-authenticated grant issuance, replay protection, explicit private-listener bind validation, separate grant-control / CONNECT data-plane handlers, and a bounded typed HMAC client.
- [x] Add the gateway runtime with split private listeners and separate internal Compose control/data networks.
- [x] Wire the isolated benchmark worker dispatch through the in-memory GrantCoordinator and private runner control client; grant tokens remain transient.
- [ ] Implement the SOCKS5-to-CONNECT adapter inside the runner and prove direct-egress denial.
- [x] Add a fail-closed runner control HTTP handler and private `cmd/runner` entrypoint; execution remains disabled without a sandbox executor.
- [x] Add the fail-closed runner service to Compose on dedicated internal runner-control and egress-data networks; keep it detached from the default/database/control networks.
- [x] Attach the worker to runner-control and add opt-in in-memory GrantCoordinator + runner client wiring; HMAC key mount is gated by explicit Compose override; existing TCP jobs remain unchanged.
- [x] Add a distinct fail-closed `benchmark_isolated` worker dispatch contract with strict ID-only payload validation.
- [x] Add a database-backed isolated plan builder for a restricted single-outbound JSON subset, public DNS validation/pinning, mandatory egress-adapter detour, and metadata-only idempotent result persistence.
- [x] Add a separate authenticated isolated benchmark API producer, audit event, admin-console control, and explicit database profile migration; enqueueing remains disabled by default.
- [x] Wire the separately gated isolated benchmark producer to the durable queue; keep its feature flag disabled until sandbox execution and network enforcement are proven.
- [ ] Implement the runner process lifecycle supervisor and complete protocol translation (the current safe translator accepts only a restricted plain-TCP JSON subset; URI, TLS, transport, plugins, and advanced options fail closed).
- [ ] Add rootless-network non-bypass tests on a disposable host before enabling engine execution.
- [x] Basic TCP endpoint reachability and latency measurement from the external control-plane worker.
- [x] Admin Config Manager controls to enqueue quick TCP tests and inspect metadata-only results.
- [ ] Controlled HTTP connectivity through proxy, reliability, and bounded throughput tests.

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
