-- Source lifecycle and fetch metadata.
ALTER TABLE sources
    ADD COLUMN IF NOT EXISTS display_name TEXT,
    ADD COLUMN IF NOT EXISTS description TEXT,
    ADD COLUMN IF NOT EXISTS last_checked_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS last_success_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS next_fetch_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS etag TEXT,
    ADD COLUMN IF NOT EXISTS last_modified TEXT,
    ADD COLUMN IF NOT EXISTS consecutive_failures INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS disabled_at TIMESTAMPTZ;
ALTER TABLE sources ADD CONSTRAINT sources_status_valid
    CHECK (status IN ('pending', 'active', 'paused', 'disabled', 'blocked', 'retired')) NOT VALID;
ALTER TABLE sources VALIDATE CONSTRAINT sources_status_valid;
ALTER TABLE sources ADD CONSTRAINT sources_failures_nonnegative CHECK (consecutive_failures >= 0);
CREATE INDEX IF NOT EXISTS sources_due_idx ON sources (next_fetch_at, created_at)
    WHERE status IN ('pending', 'active');

-- Fetch observations are metadata-only; raw response bodies are not stored here.
CREATE TABLE IF NOT EXISTS source_snapshots (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_id UUID NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    fetched_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    fetch_status TEXT NOT NULL CHECK (fetch_status IN ('success', 'not_modified', 'http_error', 'network_error', 'rejected')),
    http_status INTEGER,
    content_type TEXT,
    body_sha256 TEXT,
    body_bytes BIGINT CHECK (body_bytes IS NULL OR body_bytes >= 0),
    item_count INTEGER CHECK (item_count IS NULL OR item_count >= 0),
    etag TEXT,
    last_modified TEXT,
    error_code TEXT,
    duration_ms INTEGER CHECK (duration_ms IS NULL OR duration_ms >= 0)
);
CREATE INDEX IF NOT EXISTS source_snapshots_source_time_idx ON source_snapshots (source_id, fetched_at DESC);

ALTER TABLE configs
    ADD COLUMN IF NOT EXISTS fingerprint_algorithm TEXT NOT NULL DEFAULT 'sha256',
    ADD COLUMN IF NOT EXISTS canonicalization_version SMALLINT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS retired_at TIMESTAMPTZ;
ALTER TABLE configs ADD CONSTRAINT configs_status_valid
    CHECK (status IN ('new', 'candidate', 'verified', 'stale', 'disabled', 'rejected')) NOT VALID;
ALTER TABLE configs VALIDATE CONSTRAINT configs_status_valid;
ALTER TABLE configs ADD CONSTRAINT configs_canonicalization_version_positive CHECK (canonicalization_version > 0);
CREATE INDEX IF NOT EXISTS configs_protocol_status_idx ON configs (protocol, status);
CREATE INDEX IF NOT EXISTS configs_last_seen_idx ON configs (last_seen_at DESC);

ALTER TABLE config_versions
    ADD COLUMN IF NOT EXISTS encryption_key_id TEXT,
    ADD COLUMN IF NOT EXISTS payload_format_version SMALLINT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS first_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now();
ALTER TABLE config_versions ADD CONSTRAINT config_versions_payload_format_positive CHECK (payload_format_version > 0);
CREATE UNIQUE INDEX IF NOT EXISTS config_versions_id_config_idx ON config_versions (id, config_id);

ALTER TABLE source_config_links
    ADD COLUMN IF NOT EXISTS config_version_id UUID,
    ADD COLUMN IF NOT EXISTS last_snapshot_id UUID,
    ADD COLUMN IF NOT EXISTS sightings BIGINT NOT NULL DEFAULT 1 CHECK (sightings >= 1);
ALTER TABLE source_config_links ADD CONSTRAINT source_config_links_snapshot_fk
    FOREIGN KEY (last_snapshot_id) REFERENCES source_snapshots(id) ON DELETE SET NULL;
ALTER TABLE source_config_links ADD CONSTRAINT source_config_links_version_fk
    FOREIGN KEY (config_version_id, config_id) REFERENCES config_versions(id, config_id) ON DELETE NO ACTION;
CREATE INDEX IF NOT EXISTS source_config_links_config_idx ON source_config_links (config_id, last_seen_at DESC);

DROP INDEX IF EXISTS jobs_claim_idx;
ALTER TABLE jobs
    ADD COLUMN IF NOT EXISTS payload_version SMALLINT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS queue_name TEXT NOT NULL DEFAULT 'default',
    ADD COLUMN IF NOT EXISTS priority SMALLINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_attempts INTEGER NOT NULL DEFAULT 5,
    ADD COLUMN IF NOT EXISTS lease_owner TEXT,
    ADD COLUMN IF NOT EXISTS lease_token UUID,
    ADD COLUMN IF NOT EXISTS dedupe_key TEXT,
    ADD COLUMN IF NOT EXISTS last_error_code TEXT,
    ADD COLUMN IF NOT EXISTS started_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS completed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS cancelled_at TIMESTAMPTZ;
ALTER TABLE jobs ADD CONSTRAINT jobs_status_valid
    CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')) NOT VALID;
ALTER TABLE jobs VALIDATE CONSTRAINT jobs_status_valid;
ALTER TABLE jobs
    ADD CONSTRAINT jobs_attempts_nonnegative CHECK (attempts >= 0),
    ADD CONSTRAINT jobs_max_attempts_positive CHECK (max_attempts > 0),
    ADD CONSTRAINT jobs_priority_range CHECK (priority BETWEEN -100 AND 100),
    ADD CONSTRAINT jobs_payload_version_positive CHECK (payload_version > 0),
    ADD CONSTRAINT jobs_running_lease_required CHECK (
        status <> 'running' OR
        (lease_owner IS NOT NULL AND lease_token IS NOT NULL AND lease_until IS NOT NULL)
    );
CREATE INDEX IF NOT EXISTS jobs_claim_priority_idx ON jobs (queue_name, priority DESC, available_at, created_at)
    WHERE status = 'queued';
CREATE INDEX IF NOT EXISTS jobs_expired_lease_idx ON jobs (lease_until) WHERE status = 'running';
CREATE UNIQUE INDEX IF NOT EXISTS jobs_active_dedupe_idx ON jobs (queue_name, dedupe_key)
    WHERE dedupe_key IS NOT NULL AND status IN ('queued', 'running');

CREATE TABLE IF NOT EXISTS job_attempts (
    id BIGSERIAL PRIMARY KEY,
    job_id UUID NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    attempt_number INTEGER NOT NULL CHECK (attempt_number > 0),
    worker_id TEXT,
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ,
    outcome TEXT CHECK (outcome IS NULL OR outcome IN ('succeeded', 'retryable_failure', 'permanent_failure', 'lease_expired', 'cancelled')),
    error_code TEXT,
    duration_ms BIGINT CHECK (duration_ms IS NULL OR duration_ms >= 0),
    UNIQUE (job_id, attempt_number)
);
CREATE INDEX IF NOT EXISTS job_attempts_job_idx ON job_attempts (job_id, attempt_number DESC);

CREATE TABLE IF NOT EXISTS job_events (
    id BIGSERIAL PRIMARY KEY,
    job_id UUID NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    event_type TEXT NOT NULL,
    actor TEXT NOT NULL,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS job_events_job_time_idx ON job_events (job_id, created_at);
