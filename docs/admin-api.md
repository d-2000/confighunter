# Administrator API — Config Manager

All routes in this document are mounted under `/admin/` and require a valid administrator session cookie.

Mutating requests require:
- `X-CSRF-Token` matching the session-bound CSRF token;
- the same CSRF token in the `confighunter_csrf` cookie;
- same-origin `Origin` when supplied;
- non-cross-site Fetch Metadata when supplied.

Requests and responses use JSON. Responses include `Cache-Control: no-store`. Config payloads, encrypted blobs, and connection links are never returned.

## Routes

| Method | Path | Purpose |
|---|---|---|
| GET | `/admin/configs` | List config metadata |
| GET | `/admin/configs/{id}` | Read one config's metadata and aggregate counts |
| PATCH | `/admin/configs/{id}` | Update metadata and manager-controlled status |
| POST | `/admin/configs/import/preview` | Read-only import preview |
| POST | `/admin/configs/import` | Confirm and atomically import a batch |

### List filters

Optional query parameters: `protocol`, `status`, `visibility`, `tag`, `limit` (default 50, maximum 100), and `offset`.

### Metadata patch

Only supplied fields are changed:
- `display_name`: up to 120 characters;
- `notes`: up to 2,000 characters;
- `tags`: up to 32 unique normalized tags, each up to 32 characters;
- `visibility`: `private` or `curated`;
- `status`: `candidate`, `disabled`, or `rejected`.

The API intentionally does not allow admins to mark configs `verified` or `public`. Verification belongs to benchmark results; public visibility belongs to a separate publishing workflow.

### Import body

Both preview and import accept JSON with one `content` string containing URI-per-line, supported Base64 subscription text, or supported Xray/sing-box JSON. The content is bounded to 2 MiB. Preview does not write. Import reparses and persists atomically.

Audit events record actor, action, config ID or aggregate import counts, and changed field names. They do not record raw config text, notes, tags, or connection secrets.
