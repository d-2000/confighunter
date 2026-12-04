ALTER TABLE test_runs ADD COLUMN config_id UUID REFERENCES configs(id) ON DELETE SET NULL;
UPDATE test_runs tr SET config_id = (
	SELECT rs.config_id FROM test_results rs WHERE rs.run_id = tr.id ORDER BY rs.measured_at DESC LIMIT 1
) WHERE tr.config_id IS NULL;
ALTER TABLE test_runs ADD COLUMN error_code TEXT;
CREATE INDEX test_runs_config_started_idx ON test_runs (config_id, started_at DESC, finished_at DESC);
