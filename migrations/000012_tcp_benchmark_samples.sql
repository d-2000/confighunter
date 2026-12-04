-- Persist aggregate metadata from repeated TCP-connect observations.
ALTER TABLE test_results
    ADD COLUMN sample_count INTEGER NOT NULL DEFAULT 1,
    ADD COLUMN success_count INTEGER NOT NULL DEFAULT 1,
    ADD COLUMN reliability_pct DOUBLE PRECISION NOT NULL DEFAULT 100;

ALTER TABLE test_results
    ADD CONSTRAINT test_results_sample_counts_valid
    CHECK (sample_count >= 1 AND success_count >= 0 AND success_count <= sample_count),
    ADD CONSTRAINT test_results_reliability_valid
    CHECK (reliability_pct >= 0 AND reliability_pct <= 100);
