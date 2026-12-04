# Discovery, Parser, and Config Manager — Technical Design

**Status:** implementation design aligned with the current repository foundation.

## Existing foundation

The repository has PostgreSQL tables for sources, source snapshots, configs, versions, source-config links, and jobs; a guarded HTTPS Collector; a leased/retrying worker; encrypted config versions; and an initial URI-line parser.

The HTTP API exposes public health/readiness and authentication endpoints. Config Manager routes are mounted only beneath a reusable administrator-session middleware; unauthenticated or CSRF-invalid requests are rejected before reaching handlers.

## Discovery

Providers are pure input adapters. They return candidates only and receive no database handle, shell, credentials, or ability to fetch remote content. Candidate normalization remains a separate validation step.

Implemented adapters:
- GitHub file URLs: accepts public GitHub blob/raw file URLs and converts blob URLs to raw.githubusercontent.com URLs. Repository landing pages are rejected because they are HTML, not feed content.
- Web URL lists: accepts explicitly supplied HTTPS source URLs.
- Source batch manager: read-only preview validates and canonicalizes candidates, detects duplicates within the submitted batch and against PostgreSQL, and reports rejected entries. Registration is a separate explicit call and inserts the accepted candidates in one transaction.
- Telegram: allowlisted channel registry remains a separate pending implementation. The Bot API can deliver channel posts only from channels where the bot is a member; arbitrary public-channel history discovery is not available through the Bot API. The preferred first implementation is Bot API ingestion for explicitly allowlisted channels where the ConfigHunter bot is added. A separate optional MTProto/TDLib adapter can later read public channels using a dedicated service account and securely stored session, after explicit user approval. Do not scrape Telegram's web preview as a primary source because it is not a stable ingestion API.

The GitHub provider now supports two explicit modes: supplied file URLs, and bounded repository search through the public REST API. Search mode makes one repository-search request and inspects at most one repository tree, then returns only likely subscription/config file URLs. It never downloads candidate files; the existing guarded Collector performs that later. It rejects incomplete search/tree responses, archived repositories, forks, unsafe paths, oversized files, and truncated trees. The API client must be built from the existing guarded Collector. Search requests are serialized with a two-minute per-process interval, giving a conservative ceiling of 30 searches/hour (two API requests per search). A 403/429 stops the operation; no automatic retry is attempted. This is intentionally conservative for unauthenticated use and is not a distributed limiter if the API is later scaled to multiple replicas.

GitHub documents an unauthenticated primary REST limit of 60 requests/hour and a search-specific limit of 10 requests/minute. Search code requires authentication, so ConfigHunter does not use code search or require a personal access token for this discovery path. A future authenticated GitHub App can be considered only if the product needs higher throughput; it is not a prerequisite.

Use existing sources and source_snapshots. Lifecycle: pending -> active -> paused/disabled/blocked/retired. A candidate is normalized and deduplicated before insertion as pending. Collection is separate. A source becomes active only after successful recorded collection.

Source Manager routes are now mounted beneath the same administrator-session middleware as Config Manager. They provide paginated list/detail, single registration, metadata update, lifecycle status changes, batch preview/registration, and explicit refresh requests. Source create/update/status/batch/refresh writes and their audit records are committed transactionally. Batch registration never enqueues collection automatically; a separate refresh action queues a deduplicated job. Refresh is restricted to GitHub and Web sources while pending/active. Telegram and manual source records are not sent to the HTTPS collector; Telegram ingestion remains a separate future adapter.

## Parser

Accepted input:
- URI-per-line text subscriptions;
- Base64-wrapped text subscriptions (standard and URL-safe alphabets);
- VMess Base64 JSON URIs;
- legacy Base64 Shadowsocks URIs;
- initial sing-box JSON outbounds for VLESS, VMess, Trojan, Shadowsocks, Hysteria2, and TUIC;
- initial Xray JSON outbounds for VLESS, VMess, Trojan, and Shadowsocks.

Parsing is pure: it does not execute configs, resolve hosts, or make network connections. Each item returns protocol, canonical payload bytes, and SHA-256 fingerprint. Batch reporting includes total items, accepted, duplicate, and rejected counts. Unsupported outbounds are counted as rejected; fully invalid batches fail closed.

Canonicalization normalizes protocol and DNS hostname case, removes URI fragments and presentation-only tags/remarks from identity, and uses deterministic JSON marshaling. Transport/security settings are preserved. Canonicalization version 2 records the new endpoint/port normalization and Xray/sing-box JSON canonical forms. Future semantic changes require another version increment and regression fixtures.

Limits: body <= 2 MiB, line <= 16 KiB, and <= 1,000 unique configs. Base64 decoding is bounded.

The current JSON adapters cover common outbound shapes, not every Xray/sing-box feature or nested routing/reference graph. Unsupported or incomplete outbound shapes are rejected rather than guessed.

## Config Manager

Intake flow: raw input -> parse preview -> explicit confirmation -> encrypted persistence -> source/version links. Preview is side-effect-free and can report database-level existing fingerprints. Import reparses and writes all accepted configs in one transaction.

Reuse configs, config_versions, and source_config_links. Reuse the current AES-256-GCM Envelope and Keyring; associated data remains the config UUID. Plaintext config payloads must not enter job JSON, logs, audit metadata, or errors.

Manual imports are linked to a disabled synthetic manual source so they cannot accidentally enter the HTTPS Collector. They are private by default. Importing an existing fingerprint from another source must not silently change its visibility.

Management metadata: display name, notes, tags, and visibility (private, curated, public). Publication remains a separate explicit workflow.

Config Manager API routes are administrator-only and require a valid session plus CSRF protection for mutations. DTOs expose metadata and counts only; encrypted payload bytes and raw connection strings are never returned. Import and metadata changes write audit events in the same database transaction. Public visibility and verified status remain system-controlled until a separate publishing/benchmark workflow exists.

## Delivery sequence

1. [x] Parser batch reporting and Base64/VMess JSON support.
2. [x] Config intake service and additive migration for private-by-default metadata.
3. [x] GitHub file and Web URL-list adapters, plus source batch preview/registration.
4. [x] Initial Xray/sing-box outbound JSON support and legacy Shadowsocks normalization.
5. [x] Bounded GitHub API repository/tree search; Telegram ingestion method decision documented (Bot API allowlist first, optional MTProto later).
6. [x] Admin authentication and protected Config Manager API; Source Manager endpoints remain pending.
7. [ ] Admin UI and bulk workflows.

## Acceptance criteria

- Existing URI behavior remains covered.
- Base64 and VMess fixtures parse and deduplicate predictably.
- Xray/sing-box outbound fixtures validate protocol-specific required fields.
- Oversized bodies/lines and excessive item counts fail closed.
- Invalid lines are counted, never logged with their content.
- Source preview performs no writes; source registration is atomic and does not enqueue jobs.
- Manual config payloads are encrypted before persistence.
- New manual configs are private and never queued for public-source collection.
- Existing migrations remain unchanged; new schema is additive.
- CI runs Go tests, race detector, migration idempotency, and container build.
- No deployment, server, router, DNS, Cloudflare, or secret changes are part of repository development.
