-- Persist aggregate metadata from repeated TCP-connect observations.
ALTER TABLE test_results
    ADD COLUMN sample_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN success_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN reliability_pct DOUBLE PRECISION NOT NULL DEFAULT 0;

-- Existing results predate repeated sampling and represent one observation.
UPDATE test_results SET
    sample_count = 1,
    success_count = CASE WHEN status = 'success' THEN 1 ELSE 0 END,
    reliability_pct = CASE WHEN status = 'success' THEN 100 ELSE 0 END;

ALTER TABLE test_results
    ADD CONSTRAINT test_results_sample_counts_valid
    CHECK (sample_count >= 0 AND success_count >= 0 AND success_count <= sample_count),
    ADD CONSTRAINT test_results_reliability_valid
    CHECK (reliability_pct >= 0 AND reliability_pct <= 100);
