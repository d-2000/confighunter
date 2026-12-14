# Admin console

The console is a dependency-free single-page app embedded in the server binary (`internal/adminui/static`). It runs under the strict policy `default-src 'self'`, so it uses no inline scripts or styles, no CDN and no `innerHTML`; unit tests enforce this.

## Pages

| Page | What it does |
| --- | --- |
| Overview | KPIs, smart insights (rule-based hints computed from live state), pipeline status, 24h TCP activity, protocol and status charts, top sources and configs, recent activity |
| Sources | Filter, search and sort; per-source score and fetch health; refresh now; status changes with the server-side rules; edit; single add and bulk import with preview |
| Configs | Compact list with config identity/status, regional TCP score and stability, latency, and latest TCP test; detail drawer (metadata, regional score breakdown, test history, versions); bulk export, bulk TCP test and bulk status change; import with preview; CSV of the list |
| Scores | Sources and configs rankings with components, region filter, recalculation, CSV, methodology |
| Jobs | Queue filter by status and type, error codes, duration |
| Activity | Audit log with Persian action labels and an actor filter |
| Probes | Create (token shown once) and revoke |
| Telegram | Channels list, add, enable/disable |
| Settings | Theme, density, auto-refresh, health checks, shortcuts |

Config content is never displayed. `verified` cannot be set from the UI because the API forbids it.

## Navigation groups

The primary workspace navigation contains Overview, Sources and Configs. Settings stays under System. Scores, Jobs, Activity, Probes and Telegram remain available under **Advanced tools**; grouping them does not remove their routes, APIs, data or command-palette shortcuts.

## Shortcuts

`Ctrl/Cmd+K` command palette, `/` focus search, `g` then `o s c r j a p t x` jump to a page, `R` refresh, `T` theme, `?` help.

## Read-only endpoints added for the console

All require an admin session and return no secrets.

- `GET /admin/overview` aggregates counters, 24h activity, top sources and configs, last scheduler activity.
- `GET /admin/audit?limit&offset&actor` pages the audit log.
- `GET /admin/sources/health?ids=` fetch health and score for up to 100 sources.
- `GET /admin/configs/insights?ids=` per-region scores and counters for up to 100 configs.
- `GET /admin/scoring/{sources,configs}` rows now include display fields (name, url, protocol) and accept `ids=`.

## Testing configs from the console

Importing configs only stores them. To measure them:

1. Make sure the `worker` service is running (`docker compose ps`); it executes queued tests.
2. Open **Configs** and press **شروع تست N کانفیگ تست‌نشده** (or the play button on a row, or select rows and use the bulk bar). `POST /admin/benchmarks/run-pending` queues a quick TCP-connect test for every config that has no finished external measurement and no waiting job (up to 500 per call).
3. The **وضعیت تست** column shows *تست‌نشده*, *در صف تست*, *در حال تست* or *تست‌شده*, and the page refreshes itself while tests are pending. The overview warns when jobs sit in the queue and nothing finishes (worker probably down).

A subscription **link** is not config text. Add it under **Sources** (the console detects URLs pasted into the config import and offers to add them as sources); the worker then downloads and parses it.

## Database privileges

The runtime role `confighunter_app` is deliberately restricted. Migration `000019` lets it read `audit_logs` (it still cannot update or delete audit rows) and delete retired score history. Integration tests run the console endpoints and the scheduler as `confighunter_app` so a missing GRANT fails CI instead of production.

## Testing

`internal/adminui` tests check CSP compatibility and that every referenced asset is served. `internal/api` integration tests run the endpoints against PostgreSQL. A manual browser run (jsdom or any browser) against a seeded database is recommended after UI changes.
