-- Add an explicit event type for controlled operational smoke tests.
ALTER TABLE collector_audit_events
    DROP CONSTRAINT IF EXISTS collector_audit_events_event_type_check;

ALTER TABLE collector_audit_events
    ADD CONSTRAINT collector_audit_events_event_type_check CHECK (event_type IN (
        'fetch_started', 'fetch_succeeded', 'fetch_failed',
        'fetch_rejected', 'security_rejected', 'rate_limited',
        'concurrency_limited', 'ops_smoke'
    ));
