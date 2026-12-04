ALTER TABLE test_results
    ADD COLUMN execution_duration_ms BIGINT
    CHECK (execution_duration_ms IS NULL OR execution_duration_ms >= 0);
