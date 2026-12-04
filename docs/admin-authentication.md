# Administrator authentication

Status: backend authentication flows are implemented in the repository; PostgreSQL end-to-end tests, reusable management authorization middleware, and the admin UI remain follow-up work. Nothing is deployed or provisioned on the VPS.

## Security model

- There is no public registration endpoint. The first administrator is created by a one-shot local CLI only when no active administrator exists.
- Passwords are hashed with Argon2id (64 MiB memory, 3 iterations, parallelism 2, 16-byte random salt, 32-byte output). Password plaintext is never stored.
- TOTP follows RFC 6238, SHA-1, six digits, 30-second period, with a one-step clock-skew window. The provisioning URI is compatible with Google Authenticator and Aegis.
- TOTP secrets are encrypted with the existing AES-256-GCM keyring. The database stores ciphertext and key ID, never the clear secret. The admin UUID is used as AEAD associated data.
- Ten high-entropy one-time recovery codes are generated at enrollment. Only SHA-256 digests are stored; each code is consumed atomically and can be used once.
- Session, CSRF, and bootstrap tokens are 256-bit opaque random values. Only SHA-256 digests are persisted.
- Session cookies are HttpOnly, SameSite=Strict, Path=/, and expire after 12 hours. They are Secure when APP_ENV=production.
- The CSRF token is returned at login and also set in a SameSite=Strict, non-HttpOnly cookie so a same-origin browser client can copy it into X-CSRF-Token. Mutating authenticated requests validate the token against the digest bound to the session.
- Login failures are persisted using hashes of the normalized username+remote-peer identifier and remote-peer identifier. Five failed attempts in a rolling 15-minute window trigger throttling. The API deliberately does not trust forwarded-IP headers. Behind Cloudflare Tunnel, the API may see the tunnel connector rather than the visitor; validate this behavior before public exposure because throttling can be shared across all requests arriving through that connector. Raw IP addresses, submitted passwords, TOTP values, and recovery codes are never logged or persisted.
- Authentication endpoints accept JSON only and reject a supplied cross-origin Origin. No CORS origins are enabled.
- Health/readiness endpoints remain public. No Config Manager or other management HTTP routes are exposed yet.

## First-admin bootstrap

1. Apply migrations and ensure the restricted application database role exists.
2. Run the one-shot ops service interactively:
   `docker compose --profile ops run --rm -it bootstrap-admin`
3. The CLI requires a TTY, disables terminal echo for password entry, and asks for the username and password twice.
4. It displays the username, one-time bootstrap token, and TOTP provisioning URI once. Import the URI into Google Authenticator or Aegis. Treat the terminal output as secret; do not paste it into chat, tickets, or logs.
5. Confirm enrollment by sending JSON to `POST /auth/setup/confirm` with `bootstrap_token` and the current six-digit TOTP `code`.
6. The endpoint atomically consumes the bootstrap token, enables TOTP, records the TOTP time step, and returns ten recovery codes once. Store them securely; they cannot be retrieved again.

The bootstrap command does not start automatically and is not part of the server startup path. It must be run only after the keyring is provisioned and migrations are applied.

## HTTP endpoints

- `POST /auth/setup/confirm`: one-time bootstrap-token + TOTP enrollment; returns recovery codes once.
- `POST /auth/login`: username + password + TOTP or one unused recovery code; sets the session cookie and returns the CSRF token.
- `GET /auth/me`: validates the session and returns the administrator identity and expiry.
- `POST /auth/logout`: requires a valid session and matching `X-CSRF-Token`; revokes the session and clears both cookies.

There is no password-only fallback. Invalid credentials produce a generic response. The session token is never returned in JSON.

## Runtime keyring

The production server loads the same read-only keyring used by the worker through:
- `CONFIG_ENCRYPTION_ACTIVE_KEY_ID`
- `CONFIG_ENCRYPTION_KEYS_FILE=/run/secrets/config-encryption-keys.json`

In production, the server refuses to start if either setting is absent or the keyring cannot be loaded. Compose mounts the host keyring read-only into both server and bootstrap-admin. The bootstrap CLI uses the restricted application database role; it does not need schema or DDL privileges.

## Rollout constraints

- The API remains loopback-bound on the host. This repository change does not deploy or expose it.
- Do not run bootstrap-admin until the production keyring and database have been provisioned and migrations applied.
- Do not expose management routes until reusable authorization middleware, complete repository operations, and PostgreSQL end-to-end security tests are in place.
- Admin disable/password reset/recovery-code regeneration must revoke all active sessions when those management flows are implemented.
- No credentials, real TOTP secret, recovery codes, or production key material belong in GitHub Actions logs or repository files.

## Remaining verification

- PostgreSQL integration tests cover one-time bootstrap/setup, TOTP replay, recovery-code single use, session creation/revocation, CSRF, and persistent rate limiting. Concurrent bootstrap/login races and session-expiry edge cases still need dedicated tests.
- Security review of proxy/source-IP assumptions before public exposure through Cloudflare Tunnel.
- Admin panel setup/login/logout and recovery-code UX.
