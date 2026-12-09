-- Bound the lifetime of the one-time administrator enrollment token.
-- Existing unconfirmed bootstraps receive a fresh, short enrollment window
-- when this migration is applied; already-confirmed accounts remain NULL.
ALTER TABLE admin_users
    ADD COLUMN bootstrap_expires_at TIMESTAMPTZ;

UPDATE admin_users
SET bootstrap_expires_at = now() + interval '15 minutes'
WHERE bootstrap_token_hash IS NOT NULL
  AND totp_enabled_at IS NULL
  AND disabled_at IS NULL;

CREATE INDEX admin_users_bootstrap_expiry_idx
    ON admin_users (bootstrap_expires_at)
    WHERE bootstrap_token_hash IS NOT NULL;
