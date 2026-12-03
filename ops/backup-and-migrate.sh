#!/usr/bin/env bash
set -Eeuo pipefail

# Creates and verifies a PostgreSQL custom-format backup before applying migrations.
# Run from the deployment checkout after the new image has been built.
umask 077
state_home="${XDG_STATE_HOME:-${HOME:?HOME must be set}/.local/state}"
backup_dir="${BACKUP_DIR:-$state_home/confighunter/backups}"

# Refuse relative paths and paths inside the checkout: dumps must never enter
# the Git repository or the Docker build context, even when BACKUP_DIR is set.
case "$backup_dir" in
  /*) ;;
  *)
    echo "BACKUP_DIR must be an absolute path outside the repository checkout" >&2
    exit 1
    ;;
esac
if [[ ! -e "$backup_dir" ]]; then
  mkdir -p "$backup_dir"
  chmod 700 "$backup_dir"
elif [[ ! -d "$backup_dir" ]]; then
  echo "BACKUP_DIR must be a directory" >&2
  exit 1
fi
backup_dir="$(realpath -e -- "$backup_dir")"
checkout_root="$(git rev-parse --show-toplevel)"
checkout_root="$(realpath -e -- "$checkout_root")"
case "$backup_dir/" in
  "$checkout_root/"*)
    echo "Backup directory must be outside the repository checkout and Docker build context" >&2
    exit 1
    ;;
esac
dir_mode="$(stat -c '%a' "$backup_dir")"
dir_owner="$(stat -c '%u' "$backup_dir")"
if [[ "$dir_mode" != "700" || "$dir_owner" != "$(id -u)" ]]; then
  echo "BACKUP_DIR must be owned by the deployment user and have mode 0700" >&2
  exit 1
fi

timestamp="$(date -u +%Y%m%dT%H%M%S)-$(date +%s%N)"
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
