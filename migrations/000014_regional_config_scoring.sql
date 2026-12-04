-- Support region-scoped config score snapshots and efficient regional lookups.
ALTER TABLE test_runs
    ADD CONSTRAINT test_runs_region_format
    CHECK (region ~ '^[a-z0-9][a-z0-9_-]{0,31}$');

CREATE INDEX test_runs_region_started_idx
    ON test_runs (region, started_at DESC, id DESC);

CREATE INDEX config_scores_region_rank_idx
    ON config_scores (region, score DESC NULLS LAST, confidence DESC, calculated_at DESC)
    WHERE is_current AND status='scored' AND probe_id IS NULL;

INSERT INTO schema_migrations(version) VALUES (14) ON CONFLICT DO NOTHING;
