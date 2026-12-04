-- Probe credentials remain one-way digests; plaintext tokens are returned only at enrollment.
ALTER TABLE jobs
    ADD COLUMN probe_id UUID REFERENCES probes(id) ON DELETE SET NULL;

ALTER TABLE test_runs
    ALTER COLUMN probe_id DROP NOT NULL;

CREATE UNIQUE INDEX probes_credential_hash_idx ON probes (credential_hash);

CREATE INDEX jobs_probe_claim_idx
    ON jobs (probe_id, available_at, created_at)
    WHERE status = 'queued' AND queue_name = 'probe' AND job_type = 'probe_tcp';

CREATE INDEX probes_region_status_idx ON probes (region, status, last_seen_at DESC);

INSERT INTO schema_migrations(version) VALUES (15) ON CONFLICT DO NOTHING;
