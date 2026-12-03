# Production operations runbook

This runbook covers the first controlled deployment, PostgreSQL migrations, worker verification, and encryption-key rotation. Production secrets and database contents must never be committed to Git or pasted into chat.

## 1. Provision the central VPS

The intended layout is one central VPS outside Iran running Docker Compose and PostgreSQL. The independent `iran-vps` probe is a separate later deployment and is not part of this rollout. Do not modify home/shop routers.

Requirements on the central VPS:
- Docker Engine and the Docker Compose plugin. The supported deployment uses the host's Rootless Docker daemon; do not assume container UIDs equal host UIDs.
- A checkout of this public repository at `/opt/confighunter` (or another absolute path). A Git deploy key is not required for read-only fetches while the repository remains public. Reassess this if repository visibility changes.
- A reverse proxy with HTTPS termination in front of the server. Compose binds the application to loopback only; do not expose port 8080 directly to the Internet.
- A durable backup destination with enough free space for a PostgreSQL custom-format dump. By default, migration backups are written outside the checkout to `$HOME/.local/state/confighunter/backups` (or `$XDG_STATE_HOME/confighunter/backups` when `XDG_STATE_HOME` is set). The script creates the directory with mode `0700` and files with mode `0600` (via `umask 077`). Ensure this state directory is on durable storage and included in the backup/retention plan.

Create `.env` from `.env.example`. Generate separate URL-safe passwords with `openssl rand -hex 32`: `POSTGRES_PASSWORD` for the PostgreSQL admin/migration role and `APP_DB_PASSWORD` for the runtime role. Set `DATABASE_ADMIN_URL` to the `confighunter` admin account and `DATABASE_URL` to `confighunter_app`; both must use their matching passwords. Keep `.env` outside version control and set mode `0600`.

The Compose file passes the HTTP timeout, shutdown, and database-pool settings from `.env` to the server; database-pool settings are also passed to the worker. Keep the sample values unless there is a measured reason to change them.

## 2. Provision the encryption keyring

The worker and rotation utility read a JSON keyring file mounted read-only at `/run/secrets/config-encryption-keys.json`. The JSON object maps key IDs to base64-encoded random 32-byte keys. The active key ID is set separately using `CONFIG_ENCRYPTION_ACTIVE_KEY_ID`.

Create the directory and keyring on the VPS without printing key material. For the current VPS, the Rootless Docker daemon runs as `deploy`, and the tested host mapping for container UID/GID `65532:65532` is `165531:165531`.

First create a private parent directory owned by `deploy`. The `secrets` directory must be traversable by the mapped container identity while remaining protected by that private parent:

```sh
sudo install -d -o deploy -g deploy -m 0700 /home/deploy/.config/confighunter
sudo install -d -o 165531 -g 165531 -m 0711 /home/deploy/.config/confighunter/secrets
sudo python3 - <<'PY'
import base64, json, secrets
path = "/home/deploy/.config/confighunter/secrets/config-encryption-keys.json"
key_id = "key-2026-12-04-initial"
with open(path, "x", encoding="utf-8") as f:
    json.dump({key_id: base64.b64encode(secrets.token_bytes(32)).decode("ascii")}, f)
    f.write("\\n")
print("Created key ID:", key_id)
PY
sudo chown 165531:165531 /home/deploy/.config/confighunter/secrets/config-encryption-keys.json
sudo chmod 0400 /home/deploy/.config/confighunter/secrets/config-encryption-keys.json
```

**Rootless Docker ownership and path requirements:**
- The worker runs as container UID/GID `65532:65532`. Rootless Docker maps these IDs to host IDs; never assume the container IDs are the host IDs.
- On the current VPS, the verified mapping is `65532:65532` in the container to `165531:165531` on the host. Recalculate this mapping from the actual Rootless Docker user namespace on any other host, or after changing its configuration; replace `165531:165531` in the commands accordingly.
- Keep `/home/deploy/.config/confighunter` owned by `deploy:deploy` with mode `0700`. Set the `secrets` directory to the mapped host UID/GID with mode `0711`, and the keyring file to the mapped host UID/GID with mode `0400`. The private parent prevents other host users from traversing the path; the execute bits on `secrets` allow the mapped container identity to reach the file.
- The keyring source path must be visible in the Rootless Docker daemon's mount namespace. On this VPS, `/home/deploy/.config` is on the shared home filesystem, whereas host `/etc` is a separate mount in the daemon's namespace and is not a usable bind-mount source. Do not put this keyring under `/etc` for this deployment.
- Before starting the worker, verify that the source path is visible to the daemon and that a test process running as container UID/GID `65532:65532` can read the mounted file. Mount it read-only (`:ro`). A read test should discard file contents rather than print key material. Do not weaken the file to world-readable as a workaround.

Set these values in the VPS `.env`:
- `CONFIG_ENCRYPTION_ACTIVE_KEY_ID=key-2026-12-04-initial`
- `CONFIG_ENCRYPTION_KEYS_HOST_PATH=/home/deploy/.config/confighunter/secrets/config-encryption-keys.json`

The worker refuses to start if the active key is missing or malformed. Back up the keyring through a separate encrypted secret-management/backup channel. A database backup without its corresponding encryption keys is not a recoverable backup.

## 3. Configure the GitHub rollout gate

Create a GitHub Environment named `production` and configure required reviewers before adding its secrets. Add these environment secrets:
- `DEPLOY_HOST`: VPS hostname or IP.
- `DEPLOY_USER`: restricted deployment account.
- `DEPLOY_PATH`: absolute checkout path, for example `/opt/confighunter`.
- `DEPLOY_PORT`: SSH port; set to `6579` for the current VPS.
- `DEPLOY_SSH_PRIVATE_KEY`: deployment private key.
- `DEPLOY_KNOWN_HOSTS`: pre-verified SSH host-key line(s); do not generate trust dynamically during deployment.

The workflow only runs from `main`, uses strict SSH host-key checking, serializes production rollouts, builds the application image, starts PostgreSQL, bootstraps the restricted `confighunter_app` role, creates and verifies a database backup, applies migrations with the admin URL, and then updates the server and worker. Dispatch it manually from GitHub Actions only after the VPS and Environment gate are ready, and tick the required `confirm_production` checkbox after verifying the target and backup.

## 4. Backup and apply migrations

The server and worker use the non-superuser `confighunter_app` role, which has runtime DML and sequence privileges but no DDL or role-management rights. The `confighunter` admin role is reserved for migrations, backups and role bootstrap. `ops/bootstrap-app-role.sh` creates or updates the restricted role and grants default privileges for future migration-created tables. The migration runner uses a PostgreSQL advisory lock, applies each migration transactionally, stores checksums, rejects checksum drift, and is safe to rerun. The production workflow calls `ops/backup-and-migrate.sh`, which:
1. Checks PostgreSQL health.
2. Writes a custom-format `pg_dump` backup with restrictive permissions outside the repository checkout by default.
3. Verifies the archive with `pg_restore --list`.
4. Runs the migration container.
5. Retains the backup; it does not automatically delete or overwrite prior backups.

The default backup directory is `$HOME/.local/state/confighunter/backups`, or `$XDG_STATE_HOME/confighunter/backups` when `XDG_STATE_HOME` is set. To override it, set `BACKUP_DIR` to a dedicated, durable directory **outside the Git checkout and Docker build context**, owned by the deployment user with mode `0700`. Do not point it at a repository subdirectory; backup dumps and partial files contain database contents and must never enter source control or an image build context. The repository also excludes its root-level `backups/` directory from Git and Docker contexts as defense in depth.

For a manual maintenance window, from the deployment checkout:

```sh
docker compose build server worker migrate rotate-keys
docker compose up -d postgres
bash ./ops/bootstrap-app-role.sh
bash ./ops/backup-and-migrate.sh
docker compose up -d server worker
docker compose exec -T postgres psql -U confighunter -d confighunter -c \
  "SELECT version, checksum, applied_at FROM schema_migrations ORDER BY version;"
```

Do not treat a successful local/CI migration as proof that the destination database has been migrated. Confirm the destination `schema_migrations` rows and retain the verified dump. Restore is an explicit operator decision; this workflow never performs an automatic destructive restore.

## 5. Controlled worker, job, and audit test

No active source is required for the controlled operational smoke test. It uses a sentinel job type that the worker intentionally rejects after claiming, so it exercises the live worker poll/claim/attempt/completion path without making an external HTTP request. It refuses to run unless the worker is healthy and the collector queue is idle.

```sh
bash ./ops/smoke-test.sh
```

The script waits up to 120 seconds for the sentinel job to reach its expected `failed` terminal state, checks its lease/attempt/job-event history, then writes and reads one explicit `ops_smoke` audit event. The failed sentinel job and audit row are intentionally retained as operational evidence. No source URL, credentials, or external host are fetched. This smoke test validates worker queue operations and durable audit storage; it is not a network-fetch test.

CI additionally runs PostgreSQL-backed end-to-end collection tests (including retry and lease fencing), a durable audit logger insert/read test, migration idempotency, and keyring unit tests. A real-source fetch test should be a separate later check using an operator-selected registered HTTPS source.

## 6. Encryption key rotation

Rotation is a two-phase operation. Never remove an old key merely because a new key is active.

1. Make a verified database backup and an encrypted off-host backup of the current keyring.
2. Generate a new random 32-byte key with a new, never-reused key ID. Add it to the keyring JSON while retaining every old key.
3. Set `CONFIG_ENCRYPTION_ACTIVE_KEY_ID` to the new ID in `.env`, but do not restart the worker yet.
4. Stop the worker before rotation so it cannot write concurrently and the rotation utility is the only writer:
   `docker compose stop worker`.
5. Validate every old ciphertext without changing rows (read-only is the default):
   `docker compose run --rm rotate-keys`.
6. If validation succeeds and the backup/key escrow are verified, explicitly perform the rotation:
   `docker compose run --rm rotate-keys --apply`.
   Without `--apply`, the tool only validates and counts rows; with `--apply`, it processes 100 rows per transaction, authenticates/decrypts with each row's stored key ID, re-encrypts with the active key, and updates the key ID atomically. It aborts on unknown keys, authentication failures, or concurrent row changes.
7. Verify no rows remain on old key IDs:
   `docker compose exec -T postgres psql -U confighunter -d confighunter -c "SELECT encryption_key_id, count(*) FROM config_versions GROUP BY encryption_key_id ORDER BY encryption_key_id;"`.
8. Restart the worker: `docker compose up -d worker`. It now loads the new active key for writes. Keep old keys in encrypted escrow until every database backup containing ciphertext encrypted by them has expired and been securely deleted.

If rotation fails, leave all keys in the keyring. Completed batches are committed, so rerunning the command safely continues with remaining rows. Never discard an old key to resolve a decryption error.

## Operational boundaries

- This repository change does not provision a VPS, create GitHub Environment secrets, configure a reverse proxy, or run a production migration.
- Do not use the GitHub Actions deployment workflow until the target host, host-key pin, server checkout, keyring file, database password, backup location, and production approval gate have been configured and reviewed.
- The current per-source rate/concurrency limiter is process-local; run one worker replica until distributed quota coordination is implemented.
- The keyring file contains raw encryption keys. Restrict its owner, permissions, backup channel, and access accordingly.
