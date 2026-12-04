# Discovery, Parser, and Config Manager — Technical Design

**Status:** implementation design aligned with the current repository foundation.

## Existing foundation

The repository already has PostgreSQL tables for sources, configs, versions, source-config links, snapshots, and jobs; a guarded HTTPS Collector; a leased/retrying worker; encrypted config versions; and an initial URI-line parser.

The current parser does not decode Base64 subscription bodies or VMess JSON payloads. There is no source CRUD API, admin authentication, manual config intake workflow, or provider implementation. The HTTP API currently exposes health and readiness only.

## Discovery

Keep the existing Provider boundary. Providers return Candidate values only and receive no database handle, shell, or credentials. Candidate normalization remains a separate validation step.

Planned adapters:
- Manual: explicitly supplied HTTPS source URLs and Telegram channel identifiers/URLs.
- Web: source URLs supplied by a trusted manager; retrieval delegated to the existing Collector.
- GitHub: repository/raw-file URLs and explicitly configured public discovery queries, subject to API rate and response limits.
- Telegram: initially an allowlisted channel registry. The Bot API does not provide general-purpose history access to arbitrary public channels; automated collection requires a supported access method and explicit authorization.

Use existing sources and source_snapshots. Lifecycle: pending -> active -> paused/disabled/blocked/retired. A candidate is normalized and deduplicated before insertion as pending. Collection is separate. A source becomes active only after successful recorded collection.

Source service operations: create/update, enable/pause/disable/retire, bounded fetch request, filtered list, snapshot history, and bulk preview before confirmation. Do not expose write endpoints until admin authentication and audited authorization exist.

## Parser

Accept bounded UTF-8 text with one URI per line, Base64-wrapped text subscriptions (standard and URL-safe alphabets), and VMess Base64 JSON objects. Parsing is pure: it must not execute configs, resolve hosts, or make network connections.

Each item returns protocol, canonical payload bytes, SHA-256 fingerprint, and canonicalization version. Batch reporting includes total non-comment lines, accepted, duplicate, and rejected counts. Invalid lines may be skipped if valid items remain; empty/fully invalid batches return an error.

Canonicalization normalizes protocol and DNS hostname case, removes URI fragments from identity, and removes VMess presentation-only ps/remark fields before stable JSON marshaling. Transport/security settings are preserved. Future semantic changes require a canonicalization version increment and regression fixtures.

Limits: body <= 2 MiB, line <= 16 KiB, and <= 1,000 unique configs. Base64 decoding is bounded and attempted once.

## Config Manager

Intake flow: raw input -> parse preview -> explicit confirmation -> encrypted persistence -> source/version links. Preview is side-effect-free. Import reparses and writes all accepted configs in one transaction.

Reuse configs, config_versions, and source_config_links. Reuse the current AES-256-GCM Envelope and Keyring; associated data remains the config UUID. Plaintext config payloads must not enter job JSON, logs, audit metadata, or errors.

Manual imports are linked to a disabled synthetic manual source so they cannot accidentally enter the HTTPS Collector. They are private by default. Importing an existing fingerprint from another source must not silently change its visibility.

Management metadata: display name, notes, tags, and visibility (private, curated, public). Publication remains a separate explicit workflow.

The current API has no admin authentication. Source/config write routes must remain absent until username/password authentication, password hashing, rate limits, secure sessions, TOTP/recovery, CSRF/origin policy, and audit are implemented. Future DTOs must never return encrypted payload bytes or raw secrets.

## Delivery sequence

1. Parser batch reporting and Base64/VMess JSON support with regression tests.
2. Config intake service and additive migration for private-by-default metadata.
3. Source repository and provider adapters.
4. Admin authentication, then protected management API.
5. Admin UI and bulk workflows.
6. Telegram ingestion method decision and implementation.

## Acceptance criteria

- Existing URI behavior remains covered.
- Base64 and VMess JSON fixtures parse and deduplicate predictably.
- Oversized bodies/lines and excessive item counts fail closed.
- Invalid lines are counted, never logged with their content.
- Manual config payloads are encrypted before persistence.
- New manual configs are private and never queued for public-source collection.
- Existing migrations remain unchanged; new schema is additive.
- CI runs Go tests, race detector, migration idempotency, and container build.
- No deployment, server, router, DNS, Cloudflare, or secret changes are part of repository development.
