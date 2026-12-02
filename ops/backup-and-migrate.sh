#!/usr/bin/env bash
set -Eeuo pipefail

# Creates and verifies a PostgreSQL custom-format backup before applying migrations.
# Run from the deployment checkout after the new image has been built.
backup_dir="${BACKUP_DIR:-./backups}"
timestamp="$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "$backup_dir"
chmod 700 "$backup_dir"
backup_file="$backup_dir/confighunter-before-migrate-$timestamp.dump"
umask 077

echo "[1/4] Checking database health"
docker compose exec -T postgres pg_isready -U confighunter -d confighunter

echo "[2/4] Creating database backup: $backup_file"
docker compose exec -T postgres sh -ec 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > "$backup_file"
test -s "$backup_file"

echo "[3/4] Verifying backup archive"
docker compose exec -T postgres pg_restore --list - < "$backup_file" >/dev/null

echo "[4/4] Applying migrations"
docker compose run --rm migrate

echo "Migration completed. Verified backup retained at: $backup_file"
