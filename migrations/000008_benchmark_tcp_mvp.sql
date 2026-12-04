-- First benchmark phase: bounded public TCP reachability only.
ALTER TABLE test_runs ALTER COLUMN probe_id DROP NOT NULL;
ALTER TABLE test_runs ALTER COLUMN started_at DROP NOT NULL;
ALTER TABLE test_runs ADD COLUMN region TEXT NOT NULL DEFAULT 'external';
ALTER TABLE test_runs ADD CONSTRAINT test_runs_region_length CHECK (length(region) BETWEEN 1 AND 32);
ALTER TABLE test_runs ADD CONSTRAINT test_runs_status_valid CHECK (status IN ('queued','running','succeeded','failed','cancelled')) NOT VALID;
ALTER TABLE test_runs VALIDATE CONSTRAINT test_runs_status_valid;
CREATE INDEX test_runs_started_idx ON test_runs (started_at DESC, id DESC);
CREATE INDEX test_results_config_measured_idx ON test_results (config_id, measured_at DESC);
