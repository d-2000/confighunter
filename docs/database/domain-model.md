# ConfigHunter domain model — v1

This document is the canonical persistence contract for Source, Config, Config Version, and Job. The SQL implementation is introduced by migrations 000001 and 000002. Applied migrations are immutable; every later schema change must be an additive migration.

## Source

A **Source** is a public or manually registered location from which candidate material may be collected. It is not a configuration and is never assumed trustworthy.

- Identity: UUID, source type (github/telegram/web/manual), normalized canonical URL (unique).
- Mutable descriptive fields: display name and description.
- Lifecycle status: pending, active, paused, disabled, blocked, retired.
- Scheduling: polling interval and next-fetch time.
- Fetch health: last checked/success times, consecutive failures, ETag and Last-Modified.
- Discovery provenance: adapter or manual origin.

Source quality is derived from observations and stored in `source_scores`; it is not an editable Source identity field. The original `trust_score` column is retained only for migration compatibility and must not be read or written by new code. Retirement preserves history. A blocked source is excluded from automatic collection.

## Source Snapshot

A **Source Snapshot** records one fetch observation: source, time, outcome, HTTP metadata, digest, response size, item count, and safe error code. Raw response bodies are not stored in this table. If retained later, bodies must be encrypted in controlled object storage and referenced by an opaque storage key.

## Config

A **Config** is the stable logical identity of a normalized connection configuration. It is deduplicated by a SHA-256 fingerprint over canonical connection semantics. The record also stores the fingerprint algorithm and canonicalization version.

- Display remarks, names, source URLs, timestamps, and formatting are excluded from identity.
- Effective connection parameters are included.
- A canonicalization change requires an explicit version bump and a planned re-index; it must not silently mix fingerprint generations.
- Protocol is a normalized protocol label.
- One Config may appear in multiple Sources and have multiple immutable versions.

## Config Version

A **Config Version** is an immutable payload revision belonging to one Config. Its SHA-256 version hash is calculated over canonical plaintext payload bytes before encryption. The database stores only an authenticated-encryption envelope in `encrypted_payload`; `encryption_key_id` identifies the key version, never the key itself.

A changed effective payload creates a new version row. Existing versions are not updated in place. The source relationship records the exact version and latest snapshot in which it was observed.

## Job

A **Job** is a durable, bounded unit of work. `job_type` selects a registered handler; `payload` contains schema-validated identifiers/options, never arbitrary commands or plaintext connection data.

Allowed states: queued, running, succeeded, failed, cancelled. `payload_version` versions each job type's JSON contract independently of the schema migration version. Retryable failures are attempt outcomes, not a terminal job state: the scheduler returns the job to queued with a future `available_at` until `max_attempts` is exhausted.

Queue contract:
- Claim in a short transaction using `FOR UPDATE SKIP LOCKED`, ordered by queue, bounded priority, availability, and creation time.
- Transition to running with worker ID, opaque lease token, and expiry.
- Every heartbeat, completion, and retry update must compare the lease token (fencing).
- Expired leases are reclaimed; stale workers cannot overwrite a newer claim.
- Retries are bounded and use capped exponential backoff with jitter.
- An active dedupe key is unique within a queue.
- `job_attempts` and `job_events` preserve execution and transition history.

Job payloads must not include raw configuration content, credentials, shell commands, or unrestricted URLs. Fetch targets are resolved through registered Source IDs and SSRF policy.

## Relationships

- Source 1—N Source Snapshot.
- Source N—N Config through Source Config Link.
- Config 1—N Config Version.
- Source Config Link points to the exact Config Version and most recent Source Snapshot observed.
- Job references domain entities through typed, validated payload identifiers. Add normalized target tables only when referential integrity across multiple job types becomes necessary.

## Data handling

- Encrypt configuration payloads before persistence; decrypt only inside the isolated test-runner boundary.
- Never put plaintext config payloads in job JSON, logs, audit metadata, source snapshots, or public responses.
- Keep unmeasured metrics NULL, never zero.
- Keep probe region, engine, and measurement time attached to test observations.
