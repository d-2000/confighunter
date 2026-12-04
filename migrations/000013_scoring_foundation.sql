-- Persist versioned, explainable global scores while retaining score history.
ALTER TABLE config_scores
    ALTER COLUMN probe_id DROP NOT NULL,
    ADD COLUMN region TEXT NOT NULL DEFAULT 'global',
    ADD COLUMN score_version INTEGER NOT NULL DEFAULT 1,
    ADD COLUMN observations_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN components JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN is_current BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE source_scores
    ADD COLUMN score_version INTEGER NOT NULL DEFAULT 1,
    ADD COLUMN observations_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN components JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN is_current BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE config_scores
    ADD CONSTRAINT config_scores_score_range CHECK (score IS NULL OR score BETWEEN 0 AND 100),
    ADD CONSTRAINT config_scores_confidence_range CHECK (confidence IS NULL OR confidence BETWEEN 0 AND 100),
    ADD CONSTRAINT config_scores_observations_nonnegative CHECK (observations_count >= 0),
    ADD CONSTRAINT config_scores_version_positive CHECK (score_version > 0),
    ADD CONSTRAINT config_scores_status_valid CHECK (status IN ('scored','insufficient_data'));

ALTER TABLE source_scores
    ADD CONSTRAINT source_scores_score_range CHECK (score IS NULL OR score BETWEEN 0 AND 100),
    ADD CONSTRAINT source_scores_confidence_range CHECK (confidence IS NULL OR confidence BETWEEN 0 AND 100),
    ADD CONSTRAINT source_scores_observations_nonnegative CHECK (observations_count >= 0),
    ADD CONSTRAINT source_scores_version_positive CHECK (score_version > 0),
    ADD CONSTRAINT source_scores_status_valid CHECK (status IN ('scored','insufficient_data'));

CREATE UNIQUE INDEX config_scores_current_global_idx
    ON config_scores (config_id, region) WHERE is_current AND probe_id IS NULL;
CREATE UNIQUE INDEX source_scores_current_idx
    ON source_scores (source_id) WHERE is_current;
CREATE INDEX config_scores_rank_idx
    ON config_scores (score DESC NULLS LAST, confidence DESC, calculated_at DESC)
    WHERE is_current AND status='scored';
CREATE INDEX source_scores_rank_idx
    ON source_scores (score DESC NULLS LAST, confidence DESC, calculated_at DESC)
    WHERE is_current AND status='scored';

INSERT INTO schema_migrations(version) VALUES (13) ON CONFLICT DO NOTHING;
