-- Give both identifier rows for a login one opaque request identifier.
-- Existing historical rows remain NULL and continue to count normally.
ALTER TABLE admin_login_attempts
    ADD COLUMN attempt_id UUID;

CREATE INDEX admin_login_attempts_attempt_id_idx
    ON admin_login_attempts (attempt_id)
    WHERE attempt_id IS NOT NULL;
