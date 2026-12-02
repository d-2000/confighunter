-- Durable, redacted collector audit events. Raw URLs and response bodies are never stored.
CREATE TABLE IF NOT EXISTS collector_audit_events (
    id BIGSERIAL PRIMARY KEY,
    occurred_at TIMESTAMPTZ NOT NULL,
    source_id TEXT NOT NULL,
    event_type TEXT NOT NULL CHECK (event_type IN (
        'fetch_started', 'fetch_succeeded', 'fetch_failed',
        'fetch_rejected', 'security_rejected', 'rate_limited',
        'concurrency_limited'
    )),
    host TEXT NOT NULL DEFAULT '',
    error_code TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS collector_audit_events_source_time_idx
    ON collector_audit_events (source_id, occurred_at DESC);
CREATE INDEX IF NOT EXISTS collector_audit_events_time_idx
    ON collector_audit_events (occurred_at DESC);
