# Background scheduler

The worker can run an optional scheduler (`SCHEDULER_ENABLED=true`, default `false`). It exists so the collect, test and rank loop runs without manual API calls. It stays inside the project's security agreement: it **never executes a configuration**. It only enqueues work an administrator could already request by hand.

## What one tick does

A tick runs every `SCHEDULER_INTERVAL` (default 1m) under a PostgreSQL advisory lock. If another worker holds the lock the tick is skipped, so several workers never double-schedule.

1. **Due sources.** Sources with `status = 'active'` and `next_fetch_at` in the past get a `collect_source` job (deduplicated by the existing queue key). `pending` sources are never scheduled: the first refresh of a new source remains an explicit administrator decision, after which it becomes `active`. A source with failures waits an extra `min(failures, 6)` polling intervals and is skipped after `SCHEDULER_MAX_SOURCE_FAILURES` consecutive failures.
2. **Due benchmarks.** Configs that are not `disabled`/`rejected`, are linked to at least one source with a recent `source_config_links.last_seen_at` within `SCHEDULER_CONFIG_MAX_AGE`, and have no `external` measurement newer than `SCHEDULER_BENCHMARK_RETEST_AFTER` get a quick TCP-connect benchmark (never-measured first). Manually imported configs without a source link are not auto-benchmarked. It uses the same advisory lock, deduplication key and `benchmark.requested` audit event as the admin endpoint (actor `scheduler`). Back-pressure: nothing is queued while `SCHEDULER_MAX_QUEUED_BENCHMARKS` jobs are already waiting.
3. **Rescoring** every `SCHEDULER_SCORING_INTERVAL` (default 15m; `0` disables).
4. **Pruning** of retired score rows older than `SCORE_HISTORY_RETENTION` every `SCHEDULER_PRUNE_INTERVAL` (default 24h; `0` disables).

## Settings

| Variable | Default | Bounds |
| --- | --- | --- |
| `SCHEDULER_ENABLED` | `false` | exactly `true` or `false`, anything else is a startup error |
| `SCHEDULER_INTERVAL` | `1m` | 10s to 1h |
| `SCHEDULER_MAX_SOURCES_PER_TICK` | `20` | 1 to 500 |
| `SCHEDULER_MAX_BENCHMARKS_PER_TICK` | `50` | 1 to 1000 |
| `SCHEDULER_MAX_QUEUED_BENCHMARKS` | `200` | 1 to 5000 |
| `SCHEDULER_BENCHMARK_RETEST_AFTER` | `6h` | at least 10m |
| `SCHEDULER_CONFIG_MAX_AGE` | `168h` | at least 1h |
| `SCHEDULER_MAX_SOURCE_FAILURES` | `20` | at least 1 |
| `SCHEDULER_SCORING_INTERVAL` | `15m` | `0` or at least 1m |
| `SCHEDULER_PRUNE_INTERVAL` | `24h` | `0` or at least 1h |
| `SCORE_HISTORY_RETENTION` | `2160h` | at least 24h |

Invalid values stop the worker at startup instead of being ignored.

## Known limits

- Benchmarks are TCP-connect only. A successful connect to a CDN or fronted address does not prove the proxy works, so scores stay provisional until a handshake or engine stage exists.
- `verified` is deliberately **not** settable through the API (a unit test enforces this): it is reserved for the system. Nothing in the code base assigns it yet, so probe tasks, which require `verified`, cannot be queued until a verification stage exists. The scheduler never approves configs.
- The first successful refresh of a `pending` source is manual by design.
