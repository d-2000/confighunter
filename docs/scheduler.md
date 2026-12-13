# Background scheduler

The worker can run an optional scheduler (`SCHEDULER_ENABLED=true`, default `false`). It automatically collects from sources that an administrator has activated, but **never queues benchmark jobs**. Every benchmark run must be requested explicitly by the administrator from the console.

## What one tick does

A tick runs every `SCHEDULER_INTERVAL` (default 1m) under a PostgreSQL advisory lock. If another worker holds the lock the tick is skipped.

1. **Due sources.** Sources with `status = 'active'` and `next_fetch_at` in the past get a `collect_source` job. Jobs are deduplicated. Pending sources are never scheduled: the first refresh of a new source remains an explicit administrator decision. A source with failures waits an extra `min(failures, 6)` polling intervals and is skipped after `SCHEDULER_MAX_SOURCE_FAILURES` consecutive failures.
2. **Rescoring** every `SCHEDULER_SCORING_INTERVAL` (default 15m; `0` disables).
3. **Pruning** retired score rows older than `SCORE_HISTORY_RETENTION` every `SCHEDULER_PRUNE_INTERVAL` (default 24h; `0` disables).

Discovery and collection continue automatically for active sources. New or stale configs remain stored without being tested until the administrator selects them and confirms the TCP test action. The benchmark endpoint records the administrator as the audit actor.

## Settings

| Variable | Default | Bounds |
| --- | --- | --- |
| `SCHEDULER_ENABLED` | `false` | exactly `true` or `false` |
| `SCHEDULER_INTERVAL` | `1m` | 10s to 1h |
| `SCHEDULER_MAX_SOURCES_PER_TICK` | `20` | 1 to 500 |
| `SCHEDULER_MAX_SOURCE_FAILURES` | `20` | at least 1 |
| `SCHEDULER_SCORING_INTERVAL` | `15m` | `0` or at least 1m |
| `SCHEDULER_PRUNE_INTERVAL` | `24h` | `0` or at least 1h |
| `SCORE_HISTORY_RETENTION` | `2160h` | at least 24h |

Invalid values stop the worker at startup instead of being ignored.

## Known limits

- The current benchmark is TCP-connect only. A successful connect does not prove that a proxy works; the UI labels this limitation explicitly.
- The scheduler never approves, tests, or executes configs. Actual Xray/sing-box execution remains separately gated behind the isolated runner and egress controls.
- `verified` is reserved for a future verification stage; the scheduler never assigns it.
