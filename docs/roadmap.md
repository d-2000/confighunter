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
- [x] Profile-based repeated TCP-connect samples (quick/standard/deep) with median latency, consecutive-success jitter, and sample reliability; these remain TCP-only measurements.
- [ ] Proxy protocol handshake and bounded throughput measurements; standard/deep profiles must not be described as full proxy benchmarks until these stages exist.
- [x] Define a typed, bounded, fail-closed Xray/sing-box execution contract with no host-process fallback.
- [x] Implement the in-memory egress grant registry and TCP CONNECT relay core with pinned target, revocation, and resource ceilings.
- [x] Add HMAC-authenticated grant issuance, replay protection, explicit private-listener bind validation, separate grant-control / CONNECT data-plane handlers, and a bounded typed HMAC client.
- [x] Add the gateway runtime with split private listeners and separate internal Compose control/data networks.
- [x] Wire the isolated benchmark worker dispatch through the in-memory GrantCoordinator and private runner control client; grant tokens remain transient.
- [x] Add the fail-closed isolated benchmark worker dispatch contract and restricted database-backed plan/result persistence.
- [x] Add a separate authenticated isolated benchmark API producer, audit event, admin-console control, and explicit database profile migration; enqueueing remains disabled by default.
- [x] Add the fail-closed runner control HTTP handler and private `cmd/runner` entrypoint; execution remains disabled.
- [x] Document the target broker/sandbox trust boundary and record the current shared runner-control network as an isolation blocker.
- [ ] Select and threat-model a rootless runtime mechanism that creates per-run sandboxes without exposing the Docker socket to application or engine containers.
- [x] Prepare an opt-in Rootless Docker + gVisor disposable topology PoC; runtime selection and security certification remain pending.
- [x] Add a disposable Rootless Docker probe for the proposed sandbox-only egress-data network attachment (diagnostic groundwork only; not a security certification).
- [ ] Implement a disposable sandbox with only the egress-gateway data path; prove denial of control-plane, host, Docker API, metadata, alternate DNS, and private/link-local access on the exact Rootless Docker runtime.
- [ ] Implement the SOCKS5-to-CONNECT adapter and trusted runner supervisor with bounded config/result handoff and full per-run cleanup.
- [ ] Complete protocol translation for URI, TLS, transport, and advanced options; unsupported settings must continue to fail closed.
- [ ] Add end-to-end adversarial tests before enabling any engine benchmark job.
- [x] Basic TCP endpoint reachability and latency measurement from the external control-plane worker.
- [x] Admin Config Manager controls to enqueue quick TCP tests and inspect metadata-only results.
- [ ] Controlled HTTP connectivity through proxy, reliability, and bounded throughput tests.

## P5 — Scoring
- [x] Versioned scoring schema with explainable component metadata and retained history.
- [x] Independent initial config and source score calculation from available observations.
- [x] Confidence, freshness decay, and explicit insufficient-data state.
- [x] Region-scoped TCP config scoring from each benchmark run's persisted region label; cross-region filtering is available in the admin API. Probe authenticity and the Iran probe agent remain separate prerequisites.
- [ ] Calibrate score weights against a representative historical benchmark corpus.
- [x] Authenticated admin APIs to recalculate scores and inspect ranked config/source results.
- [x] PostgreSQL integration coverage for regional score isolation, API region filtering, insufficient-data fallback, migration region validation, and retained score history.

## P6 — Probe and publishing
- [x] Administrator-managed probe enrollment, one-time bearer credentials, revocation, and heartbeat.
- [x] Authenticated probe-only job claim with short lease and typed TCP-result submission.
- [ ] Outbound-only probe agent runtime, credential-file loading, bounded TCP executor, and graceful shutdown.
- [ ] Typed admin task producer with server-side config decryption, endpoint safety checks, and per-probe job assignment.
- [ ] Integration/security tests for concurrent claim, lease expiry/replay, credential rotation, and regional result attribution.
- [ ] Operational verification that an Iran probe is physically/network located in Iran before treating its region as trusted.
- [ ] Private API and curated public publication profiles.

## P7 — Dashboard and pwbench integration
- [ ] Operational dashboard.
- [ ] Versioned pwbench integration contract and API-key scopes.
- [ ] End-to-end, security, restore, and release regression suite.

Production deployment is a separate, explicitly approved activity and is not part of repository development.
