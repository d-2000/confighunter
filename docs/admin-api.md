# Administrator API

All routes in this document are mounted under `/admin/` and require a valid administrator session cookie.

Mutating requests require:
- `X-CSRF-Token` matching the session-bound CSRF token;
- the same CSRF token in the `confighunter_csrf` cookie;
- same-origin `Origin` when supplied;
- non-cross-site Fetch Metadata when supplied.

Metadata endpoints use JSON. Config payloads and encrypted blobs are never returned by ordinary reads; explicitly requested version downloads and exports return plaintext connection entries to an authenticated administrator. Sensitive responses use `Cache-Control: no-store`.

## Config Manager

| Method | Path | Purpose |
|---|---|---|
| GET | `/admin/configs` | List config metadata |
| GET | `/admin/configs/{id}` | Read one config's metadata and aggregate counts |
| PATCH | `/admin/configs/{id}` | Update metadata and manager-controlled status |
| POST | `/admin/configs/import/preview` | Read-only import preview |
| POST | `/admin/configs/import` | Confirm and atomically import a batch |
| GET | `/admin/configs/{id}/versions` | List version metadata without payloads |
| GET | `/admin/configs/{id}/versions/{version_id}/download` | Download one exact decrypted version as text |
| POST | `/admin/configs/export` | Export latest versions for explicitly selected config IDs as text |

List filters: `protocol`, `status`, `visibility`, `tag`, `limit` (default 50, maximum 100), and `offset`.

Metadata patch fields:
- `display_name`: up to 120 characters;
- `notes`: up to 2,000 characters;
- `tags`: up to 32 unique normalized tags, each up to 32 characters;
- `visibility`: `private` or `curated`;
- `status`: `candidate`, `disabled`, or `rejected`.

Admins cannot mark configs `verified` or `public`. Verification belongs to benchmark results; public visibility belongs to a separate publishing workflow.

Import preview and import accept JSON with one `content` string containing URI-per-line, supported Base64 subscription text, or supported Xray/sing-box JSON. Content is bounded to 2 MiB. Preview does not write. Import reparses and persists atomically.

Audit events record actor, action, config ID/version ID or selected config IDs/count, import counts, and changed field names. They do not record raw config text, notes, tags, or connection secrets.

### Version download and bulk export

`GET /admin/configs/{id}/versions` returns version IDs, hashes, and timestamps only. Download requires both the config ID and exact version ID; the server decrypts with the key ID stored for that version and verifies SHA-256 integrity before returning a text file. `POST /admin/configs/export` accepts `{\"config_ids\":[...]}` and exports the latest stored version for each explicitly selected config, preserving request order. The request must contain 1–500 unique UUIDs; missing configs/versions fail the whole export. Both download paths require an authenticated administrator, use `no-store` and `nosniff`, and write an audit event atomically with the successful read. Export output is newline-delimited and suitable for subscription import; VMess JSON payloads are re-encoded as `vmess://` Base64 links. The API never exposes encryption keys or ciphertext.

## Source Manager

| Method | Path | Purpose |
|---|---|---|
| GET | `/admin/sources` | List sources with type/status filters and pagination |
| POST | `/admin/sources` | Register one source |
| GET | `/admin/sources/{id}` | Read source metadata |
| PATCH | `/admin/sources/{id}` | Update name, description, or polling interval |
| POST | `/admin/sources/{id}/status` | Change lifecycle status |
| POST | `/admin/sources/{id}/refresh` | Queue an explicit collection job |
| POST | `/admin/sources/import/preview` | Validate a source batch without writes |
| POST | `/admin/sources/import` | Confirm and atomically register a source batch |

### Source list filters

Optional query parameters: `type` (`github`, `telegram`, `web`, `manual`), `status` (`pending`, `active`, `paused`, `disabled`, `blocked`, `retired`), `limit` (default 50, maximum 100), and `offset` (maximum 100,000).

### Create source

JSON fields: `type`, `url`, optional `name`, and optional `description`. URLs pass the existing HTTPS-only candidate normalization and safety checks. Duplicate canonical URLs are not inserted again; the response reports `created: false`.

### Update source

Only supplied fields are changed:
- `name`: up to 120 characters; an empty string clears it;
- `description`: up to 2,000 characters; an empty string clears it;
- `polling_interval_seconds`: 300 through 604,800 seconds.

### Lifecycle status

Status changes are limited to the known source lifecycle. A source cannot be manually marked `active` until it has a recorded successful fetch. Retired/disabled/blocked sources cannot be refreshed until re-enabled.

### Batch import

Both preview and import accept JSON fields `type`, `content` (newline-separated URLs), and optional `limit` (maximum 1,000). The request body is bounded to 256 KiB. Preview validates and detects in-batch/database duplicates without writes. Import reparses and registers accepted candidates in one transaction. Registration never automatically starts collection.

Batch URL-list adapters are currently wired for GitHub file URLs and Web URLs. GitHub repository/tree search remains a separate discovery adapter and is not exposed as an admin query endpoint yet. Telegram channels can be registered as source records, but Telegram ingestion is not implemented; do not treat a registered channel URL as a working collector source.

### Refresh

Refresh is an explicit action and queues a deduplicated `collect_source` job in the same transaction as its audit event. It is currently supported only for GitHub and Web sources, and only while their status is `pending` or `active`. Telegram ingestion and manual imports use separate pipelines and return an unsupported-operation response rather than pretending to collect.

Source audit events record the actor, action, source ID, and aggregate batch counts or changed field names. They never store submitted batch content or credentials. All source write operations and their audit records are committed atomically.

## Benchmark MVP

| Method | Path | Purpose |
|---|---|---|
| POST | `/admin/configs/{id}/benchmark` | Queue a deduplicated quick TCP-connect measurement |
| GET | `/admin/configs/{id}/benchmarks` | Read up to 20 metadata-only benchmark results |

Only profile `quick` is currently accepted. A benchmark is queued only after an authenticated administrator explicitly requests it; bulk actions require a prior selection and confirmation in the console. Each accepted request records `benchmark.requested` with the administrator username as actor. There is no endpoint that automatically queues all untested configs. The worker resolves the config endpoint, rejects non-public DNS answers, pins the connection to the validated IP, and records TCP connect latency or a coarse error code. It does not launch Xray/sing-box, perform proxy handshakes, or mark configs verified. See `docs/benchmark-mvp.md`.
