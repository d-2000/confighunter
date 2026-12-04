# Administrator authentication design

Status: foundation implemented; HTTP login/session integration and first-admin provisioning remain follow-up work.

## Security model

- A single administrator identity model is used initially. The database schema permits more than one administrator for future recovery/role expansion, but no public registration endpoint exists.
- Passwords are hashed with Argon2id (64 MiB memory, 3 iterations, parallelism 2, 16-byte random salt, 32-byte output). Password plaintext is never stored.
- TOTP follows RFC 6238, SHA-1, six digits, 30-second period, with a one-step clock-skew window. The provisioning URI is compatible with Google Authenticator and Aegis.
- TOTP secrets are encrypted with the existing AES-256-GCM keyring. The database stores ciphertext and key ID, never the clear secret. The admin UUID is used as AEAD associated data.
- Ten high-entropy one-time recovery codes are generated at enrollment. Only SHA-256 digests are stored; each code must be consumed atomically and can be used once.
- Session and bootstrap tokens are 256-bit opaque random values. Only SHA-256 digests are persisted.
- Session cookies must be HttpOnly, Secure in production, SameSite=Strict, Path=/, and bounded to a short lifetime. Mutating authenticated requests must additionally validate a CSRF token bound to the session.
- Login rate limits are persistent and keyed by hashes of the normalized username plus a client network identifier. Raw IP addresses, submitted passwords, TOTP values, and recovery codes must never be logged or persisted.
- Health/readiness endpoints remain public. Every future management endpoint must be registered behind authentication and authorization by default.

## Bootstrap lifecycle

1. A local one-shot CLI creates the first admin only when no active admin exists. It prompts for username and password without echoing the password.
2. The CLI generates a TOTP secret and a one-time bootstrap token, encrypts the secret using the application keyring, and stores only the bootstrap token digest.
3. The CLI displays the otpauth provisioning URI and bootstrap token once. The administrator imports the URI into Google Authenticator or Aegis.
4. A setup-confirm endpoint accepts the bootstrap token and current TOTP code. On success it atomically consumes the token, enables TOTP, and returns ten recovery codes once.
5. The first normal login requires username, password, and TOTP (or one unused recovery code). There is no password-only fallback.

## HTTP session lifecycle

- Login validates password and second factor, then creates a random session token and independent CSRF token.
- The raw session token is set only in an HttpOnly cookie; the CSRF token is returned to the browser for an X-CSRF-Token header.
- The database stores token digests, expiry, revocation and last-seen timestamps.
- Logout revokes the current session and clears the cookie.
- Admin disable/password reset/recovery-code regeneration must revoke all active sessions.
- No arbitrary CORS origins, wildcard origins, or credentialed cross-origin requests are allowed.

## Rollout constraints

- The API remains loopback-bound and is not deployed as part of this PR.
- The server must load the same read-only keyring used by the worker before enabling TOTP-backed authentication.
- Do not expose management routes until the complete login, session, CSRF, authorization and bootstrap flows are implemented and covered by integration tests.
- No credentials, real TOTP secret, recovery codes, or production key material belong in GitHub Actions logs or repository files.

## Current implementation boundary

This increment adds the database schema and independently tested cryptographic primitives only. It intentionally does not expose login, setup, session, or management HTTP routes yet. Those routes must be delivered together with the repository operations and end-to-end PostgreSQL tests, not as partially protected handlers.
