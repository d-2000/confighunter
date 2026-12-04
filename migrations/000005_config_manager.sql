-- Metadata and privacy controls for controlled config intake.
ALTER TABLE configs
    ADD COLUMN IF NOT EXISTS display_name TEXT,
    ADD COLUMN IF NOT EXISTS notes TEXT,
    ADD COLUMN IF NOT EXISTS tags TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS visibility TEXT NOT NULL DEFAULT 'private';

ALTER TABLE configs
    ADD CONSTRAINT configs_visibility_valid
    CHECK (visibility IN ('private', 'curated', 'public')) NOT VALID;
ALTER TABLE configs VALIDATE CONSTRAINT configs_visibility_valid;

CREATE INDEX IF NOT EXISTS configs_visibility_status_idx
    ON configs (visibility, status, last_seen_at DESC);
CREATE INDEX IF NOT EXISTS configs_tags_idx
    ON configs USING GIN (tags);
