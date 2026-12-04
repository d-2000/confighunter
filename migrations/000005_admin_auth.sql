-- Administrator identity, one-time bootstrap, TOTP recovery and opaque sessions.
-- Passwords and recovery codes are stored only as one-way hashes. TOTP secrets
-- are AES-GCM ciphertext encrypted by the application keyring.
CREATE TABLE admin_users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    totp_secret_ciphertext BYTEA NOT NULL,
    totp_key_id TEXT NOT NULL,
    bootstrap_token_hash BYTEA UNIQUE CHECK (bootstrap_token_hash IS NULL OR octet_length(bootstrap_token_hash) = 32),
    totp_enabled_at TIMESTAMPTZ,
    totp_last_used_step BIGINT NOT NULL DEFAULT -1 CHECK (totp_last_used_step >= -1),
    disabled_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT admin_users_username_format CHECK (
        length(username) BETWEEN 3 AND 64 AND username = lower(username)
        AND username ~ '^[a-z0-9][a-z0-9._-]*$'
    )
);
CREATE UNIQUE INDEX admin_users_username_unique_idx ON admin_users (username)
    WHERE disabled_at IS NULL;

CREATE TABLE admin_recovery_codes (
    id BIGSERIAL PRIMARY KEY,
    admin_id UUID NOT NULL REFERENCES admin_users(id) ON DELETE CASCADE,
    code_hash BYTEA NOT NULL UNIQUE CHECK (octet_length(code_hash) = 32),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    used_at TIMESTAMPTZ
);
CREATE INDEX admin_recovery_codes_admin_unused_idx
    ON admin_recovery_codes (admin_id, id) WHERE used_at IS NULL;

CREATE TABLE admin_sessions (
    token_hash BYTEA PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    admin_id UUID NOT NULL REFERENCES admin_users(id) ON DELETE CASCADE,
    csrf_hash BYTEA NOT NULL CHECK (octet_length(csrf_hash) = 32),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    CONSTRAINT admin_sessions_expiry_after_creation CHECK (expires_at > created_at)
);
CREATE INDEX admin_sessions_admin_active_idx
    ON admin_sessions (admin_id, expires_at) WHERE revoked_at IS NULL;
CREATE INDEX admin_sessions_expiry_idx ON admin_sessions (expires_at);

-- Store only hashed identifiers, never raw IP addresses or submitted usernames.
CREATE TABLE admin_login_attempts (
    id BIGSERIAL PRIMARY KEY,
    identifier_hash BYTEA NOT NULL CHECK (octet_length(identifier_hash) = 32),
    attempted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    succeeded BOOLEAN NOT NULL DEFAULT false
);
CREATE INDEX admin_login_attempts_identifier_time_idx
    ON admin_login_attempts (identifier_hash, attempted_at DESC);

