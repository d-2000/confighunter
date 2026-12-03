#!/usr/bin/env bash
set -Eeuo pipefail

# Creates and verifies a PostgreSQL custom-format backup before applying migrations.
# Run from the deployment checkout after the new image has been built.
umask 077
state_home="${XDG_STATE_HOME:-${HOME:?HOME must be set}/.local/state}"
backup_dir="${BACKUP_DIR:-$state_home/confighunter/backups}"
timestamp="$(date -u +%Y%m%dT%H%M%S)-$(date +%s%N)"
mkdir -p "$backup_dir"
chmod 700 "$backup_dir"
backup_file="$backup_dir/confighunter-before-migrate-$timestamp.dump"
backup_tmp="$backup_file.partial"
trap 'rm -f "$backup_tmp"' EXIT

echo "[1/4] Checking database health"
docker compose exec -T postgres pg_isready -U confighunter -d confighunter

echo "[2/4] Creating database backup"
docker compose exec -T postgres sh -ec 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > "$backup_tmp"
test -s "$backup_tmp"

echo "[3/4] Verifying backup archive"
docker compose exec -T postgres pg_restore --list - < "$backup_tmp" >/dev/null
mv -- "$backup_tmp" "$backup_file"

echo "[4/4] Applying migrations"
docker compose run --rm migrate

echo "Migration completed. Verified backup retained at: $backup_file"
