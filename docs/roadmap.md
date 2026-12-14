# ConfigHunter v1.0 roadmap

This roadmap tracks repository implementation, not production deployment. A checked item means code and/or tests are present; it does not imply production rollout or security certification. The immediate product target is the personal v1 defined in [product-scope-personal-v1.md](product-scope-personal-v1.md); publishing, relay, pwbench integration, multi-user operation, and elaborate reporting are deferred unless the owner explicitly revises that scope.

## P0 — Foundation
- [x] Repository structure, Go entry points, configuration, logging, PostgreSQL connection, health/readiness endpoints.
- [x] Initial schema and security/development notes.
- [x] Verify clean build, tests, migration idempotency, and container build in CI.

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
- [x] Bounded GitHub API repository/tree search; candidate files are fetched only by the guarded Collector.
- [x] Telegram Bot API webhook ingestion for explicitly allowlisted channels, update deduplication, and private encrypted config import.
- [ ] Optional MTProto/TDLib adapter for public channel history using a dedicated service account, subject to explicit approval.

## P3 — Parsing and deduplication
- [x] URI-line parsing for supported schemes.
- [x] Base64-wrapped text subscription parsing and VMess Base64 JSON parsing.
- [x] Batch preview counts for accepted, duplicate, and rejected entries.
- [x] SHA-256 canonical fingerprints and fragment/VMess remark normalization.
- [x] Initial sing-box outbound JSON parsing for VLESS, VMess, Trojan, Shadowsocks, Hysteria2, and TUIC.
- [x] Initial Xray outbound JSON parsing for VLESS, VMess, Trojan, and Shadowsocks.
- [x] Legacy Base64 Shadowsocks URI normalization.
- [x] Canonicalization version 2 for normalized VMess, Xray, and sing-box identities.
- [ ] Broader Xray/sing-box compatibility fixtures and additional subscription formats.
- [ ] Comprehensive regression corpus and cross-version migration/deduplication review.

## P3.5 — Config Manager and administrator experience
- [x] Additive schema for display name, notes, tags, and private/curated/public visibility.
- [x] Transactional manual-import service reusing the existing encryption envelope.
- [x] Database-level duplicate reporting in import preview and import results.
- [x] Admin-only Config list/detail/metadata/status APIs with pagination and filters; payloads never exposed.
- [x] Protected bulk import preview/confirmation API with transactional audit records.
- [x] Embedded Persian admin web console with login, one-time TOTP setup confirmation, recovery-code display, Source/Config/Telegram management, and job status views.
- [ ] UX/UI design system and polished responsive admin dashboard based on the user's selected visual reference.
- [ ] Full UI coverage for bulk workflows, benchmark analysis, scoring, probe operations, backups, alerts, and publishing.

## P3.8 — Administrator authentication and management APIs
- [x] Administrator, recovery-code, session, bootstrap-token, and login-attempt schema.
- [x] Argon2id password hashing and strict hash validation.
- [x] RFC 6238 TOTP generation/verification and Google Authenticator/Aegis provisioning URI.
- [x] AES-256-GCM encrypted TOTP secret storage using the external keyring.
- [x] One-time bootstrap CLI with hidden password entry.
- [x] One-time bootstrap confirmation, atomic TOTP replay protection, and single-use recovery codes.
- [x] Password + TOTP/recovery-code login, opaque database-digest sessions, secure cookies, and logout revocation.
- [x] CSRF, same-origin JSON request checks, and persistent login throttling.
- [ ] Concurrent bootstrap/login races, session-expiry edge cases, and full security regression review.
- [x] Reusable session authorization middleware with CSRF, same-origin and Fetch Metadata checks.
- [x] Protected Config and Source Manager APIs with transactional audit events.
- [x] Source batch preview and atomic batch registration APIs.
- [x] Explicit, deduplicated refresh requests for supported GitHub/Web sources.
- [x] Read-only, paginated administrator Job status API.

## P4 — Controlled testing and trusted runner
- [x] Quick TCP-connect benchmark MVP with DNS/IP safety policy, bounded timeout, encrypted config retrieval, durable queue integration, and metadata-only result storage.
- [x] Repeated TCP-connect profiles (quick/standard/deep) with median latency, jitter, and sample reliability; these remain TCP-only measurements.
- [ ] Proxy protocol handshake and bounded throughput measurements.
- [x] Typed, bounded, fail-closed Xray/sing-box execution contract with no host-process fallback.
- [x] In-memory egress grant registry and TCP CONNECT relay core with pinned target, revocation, and resource ceilings.
- [x] HMAC-authenticated grant issuance, replay protection, private-listener validation, split grant-control/CONNECT data-plane handlers, and bounded typed HMAC client.
- [x] Gateway runtime with split private listeners and separate internal Compose control/data networks.
- [x] Fail-closed isolated benchmark dispatch and restricted plan/result persistence; enqueueing remains disabled by default.
- [x] Authenticated isolated benchmark API producer, audit event, admin-console control, and explicit database profile migration.
- [x] Fail-closed runner control HTTP handler and private `cmd/runner` entrypoint; execution remains disabled.
- [x] Document target broker/sandbox trust boundary and shared runner-control network isolation blocker.
- [x] Prepare an opt-in Rootless Docker + gVisor disposable topology PoC; this is diagnostic groundwork, not certification.
- [x] Add disposable Rootless Docker probes for proposed sandbox-only egress-data network attachment; not security certification.
- [x] Define typed Trusted Runner Broker lifecycle contract, serialized execution state, bounded validation, cleanup attempts, and fail-closed unhealthy latch (PR #53).
- [ ] Select and threat-model a rootless runtime mechanism without exposing Docker socket to application or engine containers.
- [ ] Prove sandbox denial of control-plane, host, Docker API, metadata, alternate DNS, IPv6/UDP bypass, and private/link-local access on the exact runtime.
- [ ] Implement SOCKS5-to-CONNECT adapter and trusted runner supervisor with bounded config/result handoff and full per-run cleanup.
- [ ] Complete protocol translation for URI, TLS, transport, and advanced options; unsupported settings must fail closed.
- [ ] Add end-to-end adversarial tests before enabling any engine benchmark job.
- [x] Basic TCP endpoint reachability and latency measurement from the external control-plane worker.
- [x] Admin controls to enqueue quick TCP tests and inspect metadata-only results.
- [ ] Controlled HTTP connectivity through proxy, reliability, and bounded throughput tests.

## P4b — Automation
- [x] Opt-in background scheduler in the worker (`SCHEDULER_ENABLED=true`): queues collection for active sources that are due (with failure back-off and a failure cap), recalculates scores, and prunes history. It never queues benchmark jobs. Leader-locked so multiple workers never double-schedule. See `docs/scheduler.md`.
- [x] Oversized feeds are truncated at the per-source config limit (`truncated_at_limit` on the snapshot) instead of being rejected whole.
- [ ] System-controlled promotion to `verified` (for example after repeated successful tests including a handshake stage). Today nothing assigns `verified`, the API forbids setting it by hand, and probe tasks require it, so probe benchmarks cannot be queued yet.
- [ ] TLS/SNI handshake stage between TCP connect and engine tests.
- [x] Admin console rewrite: dashboard with smart insights, sources/configs/scores/jobs/activity/probes/telegram/settings pages, command palette, dark/light themes, responsive layout (see `docs/admin-console.md`).
- [x] Fixed audit logging for manual benchmarks, isolated benchmarks, probes and Telegram channels, which failed on real PostgreSQL.
- [ ] Top-100 configs / top-5 subscriptions publishing endpoints and Telegram bot. **Deferred beyond personal v1.**

## P5 — Scoring
- [x] Versioned scoring schema with explainable component metadata and retained history.
- [x] Independent initial config and source score calculation from available observations.
- [x] Confidence, freshness decay, and explicit insufficient-data state.
- [x] Region-scoped TCP config scoring from each benchmark run's persisted region label.
- [x] Authenticated admin APIs to recalculate scores and inspect ranked config/source results.
- [x] PostgreSQL integration coverage for regional score isolation, API region filtering, insufficient-data fallback, migration region validation, and retained score history.
- [x] Source score v3 based on config quality, originality, supply freshness and fetch success; sources with no tested configs stay `insufficient_data`.
- [x] Score history written only on real change, in-place refresh otherwise, plus retention pruning.
- [x] Config reliability weighted by sample count.
- [ ] Calibrate score weights against a representative historical benchmark corpus.

## P6 — Probe and publishing
- [x] Administrator-managed probe enrollment, one-time bearer credentials, revocation, and heartbeat.
- [x] Authenticated probe-only job claim with short lease and typed TCP-result submission.
- [x] Outbound-polling probe agent, credential-file loading, bounded TCP executor, HTTPS enforcement, and graceful shutdown (PR #52).
- [x] Typed admin task producer with server-side config decryption, endpoint safety checks, and per-probe job assignment (PR #52).
- [x] Expired-lease recovery, bounded retry/attempt exhaustion, replay rejection, and per-attempt history.
- [ ] Additional concurrency, credential rotation, and regional attribution adversarial tests.
- [ ] Operational verification that an Iran probe is physically/network located in Iran before trusting its region.
- [ ] Private API and curated public publication profiles. **Deferred beyond personal v1.**

## P7 — Dashboard, backups, and pwbench integration
- [ ] Operational dashboard with responsive desktop/mobile layouts, accessible components, and a consistent design system.
- [ ] Internal Alpha manual encrypted recovery bundle and isolated-database restore implementation; perform a real disposable restore and verify all encrypted versions before marking complete.
- [ ] Scheduled backups, retention policy, automated backup reporting/alerts, and production recovery/cutover runbook.
- [ ] Alerts center and Telegram notifications with deduplication and retry.
- [ ] Versioned pwbench integration contract and API-key scopes. **Deferred beyond personal v1.**
- [ ] End-to-end, security, restore, and release regression suite.

## P8 — Production operations (separate approval)
- [ ] Provision and harden external control-plane VPS.
- [ ] Provision/verify Iran probe VPS and trusted region attribution.
- [ ] Configure DNS, HTTPS ingress/tunnel, secrets, keyring, backup destination, and monitoring.
- [ ] Production rollout only after explicit deployment approval and recovery verification.

Production deployment is separate from repository development and always requires explicit approval.
