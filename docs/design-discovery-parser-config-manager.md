# Discovery, Parser, and Config Manager — Technical Design

**Status:** implementation design aligned with the current repository foundation.

## Existing foundation

The repository has PostgreSQL tables for sources, source snapshots, configs, versions, source-config links, and jobs; a guarded HTTPS Collector; a leased/retrying worker; encrypted config versions; and an initial URI-line parser.

The HTTP API currently exposes health and readiness only. No management routes are exposed because admin authentication is not yet implemented.

## Discovery

Providers are pure input adapters. They return candidates only and receive no database handle, shell, credentials, or ability to fetch remote content. Candidate normalization remains a separate validation step.

Implemented adapters:
- GitHub file URLs: accepts public GitHub blob/raw file URLs and converts blob URLs to raw.githubusercontent.com URLs. Repository landing pages are rejected because they are HTML, not feed content.
- Web URL lists: accepts explicitly supplied HTTPS source URLs.
- Source batch manager: read-only preview validates and canonicalizes candidates, detects duplicates within the submitted batch and against PostgreSQL, and reports rejected entries. Registration is a separate explicit call and inserts the accepted candidates in one transaction.
- Telegram: allowlisted channel registry remains a separate pending implementation.

The current GitHub adapter does not perform repository search or discover arbitrary files. GitHub API search requires a separately designed bounded query/rate-limit strategy. The unauthenticated REST API has a primary request limit and search-specific limits; do not treat it as an unlimited crawler.

Use existing sources and source_snapshots. Lifecycle: pending -> active -> paused/disabled/blocked/retired. A candidate is normalized and deduplicated before insertion as pending. Collection is separate. A source becomes active only after successful recorded collection.

No bulk registration path automatically enqueues collection jobs. Source write endpoints remain absent until admin authentication and audited authorization exist.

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

The current API has no admin authentication. Source/config write routes must remain absent until username/password authentication, password hashing, rate limits, secure sessions, TOTP/recovery, CSRF/origin policy, and audit are implemented. Future DTOs must never return encrypted payload bytes or raw secrets.

## Delivery sequence

1. [x] Parser batch reporting and Base64/VMess JSON support.
2. [x] Config intake service and additive migration for private-by-default metadata.
3. [x] GitHub file and Web URL-list adapters, plus source batch preview/registration.
4. [x] Initial Xray/sing-box outbound JSON support and legacy Shadowsocks normalization.
5. [ ] GitHub API repository search and Telegram ingestion method decision.
6. [ ] Admin authentication, then protected management API.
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
