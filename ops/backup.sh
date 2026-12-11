#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
command -v docker >/dev/null || { echo "docker is required" >&2; exit 1; }
command -v age >/dev/null || { echo "age is required" >&2; exit 1; }
command -v jq >/dev/null || { echo "jq is required" >&2; exit 1; }
command -v python3 >/dev/null || { echo "python3 is required" >&2; exit 1; }
command -v sha256sum >/dev/null || { echo "sha256sum is required" >&2; exit 1; }
state_home="${XDG_STATE_HOME:-${HOME:?HOME must be set}/.local/state}"
backup_dir="${BACKUP_DIR:-$state_home/confighunter/backups}"
case "$backup_dir" in /*) ;; *) echo "BACKUP_DIR must be absolute" >&2; exit 1 ;; esac
mkdir -p -- "$backup_dir"; chmod 700 "$backup_dir"; backup_dir="$(realpath -e -- "$backup_dir")"
if [[ -n "${GITHUB_WORKSPACE:-}" && "$backup_dir/" == "$(realpath -e "$GITHUB_WORKSPACE")/"* ]]; then
  echo "Backup directory must be outside the repository checkout" >&2; exit 1
fi
if [[ "$(stat -c '%a' "$backup_dir")" != "700" || "$(stat -c '%u' "$backup_dir")" != "$(id -u)" ]]; then
  echo "Backup directory must be owned by current user with mode 0700" >&2; exit 1
fi
compose_json="$(docker compose config --format json)"
keyring_source="$(jq -er '.services.server.volumes[] | select(.target == "/run/secrets/config-encryption-keys.json") | .source' <<<"$compose_json")"
database_name="$(jq -er '.services.postgres.environment.POSTGRES_DB' <<<"$compose_json")"
if [[ "$keyring_source" != /* || ! -f "$keyring_source" || -L "$keyring_source" ]]; then
  echo "Configured keyring must be an absolute regular non-symlink file" >&2; exit 1
fi
keyring_mode="$(stat -c '%a' "$keyring_source")"
if (( (8#$keyring_mode & 8#22) != 0 )); then
  echo "Keyring must not be writable by group or others" >&2; exit 1
fi
timestamp="$(date -u +%Y%m%dT%H%M%S)-$(date +%s%N)"
final="$backup_dir/confighunter-$timestamp.tar.gz.age"; partial="$final.partial"
tmp="$(mktemp -d "$backup_dir/.confighunter-backup.XXXXXX")"; chmod 700 "$tmp"
cleanup() { rm -rf -- "$tmp"; rm -f -- "$partial"; }; trap cleanup EXIT
echo "[1/5] Checking PostgreSQL"
docker compose exec -T postgres pg_isready -U confighunter -d "$database_name"
echo "[2/5] Creating database dump"
docker compose exec -T postgres sh -ec 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > "$tmp/database.dump"
test -s "$tmp/database.dump"
docker compose exec -T postgres pg_restore --list < "$tmp/database.dump" >/dev/null
echo "[3/5] Copying matching encryption keyring"
# Read through the server process: rootless Docker maps the container UID to
# an unmapped host UID, so the deploy user cannot read the bind-mounted file directly.
docker compose exec -T server /app/export-keyring > "$tmp/keyring.json"
if [[ ! -f "$tmp/keyring.json" || -L "$tmp/keyring.json" ]]; then
  echo "Copied keyring must be a regular non-symlink file" >&2; exit 1
fi
chmod 600 "$tmp/keyring.json"
python3 - "$tmp/keyring.json" <<'PY'
import base64
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as keyring_file:
    keyring = json.load(keyring_file)

if not isinstance(keyring, dict) or not keyring:
    raise SystemExit("Keyring must be a non-empty JSON object")

for key_id, encoded_key in keyring.items():
    if not isinstance(key_id, str) or not key_id:
        raise SystemExit("Keyring contains an invalid key ID")
    if not isinstance(encoded_key, str):
        raise SystemExit(f"Key {key_id!r} must have a Base64 string value")
    try:
        decoded_key = base64.b64decode(encoded_key, validate=True)
    except (ValueError, base64.binascii.Error) as exc:
        raise SystemExit(f"Key {key_id!r} is not valid Base64: {exc}")
    if len(decoded_key) != 32:
        raise SystemExit(f"Key {key_id!r} must decode to exactly 32 bytes")
PY
cat > "$tmp/README.txt" <<EOF
ConfigHunter manual recovery bundle
Created UTC: $timestamp
Database: $database_name
Contents: database.dump, keyring.json, SHA256SUMS
Encrypted with age using a passphrase entered interactively.
Keep the passphrase separately. Losing it makes the bundle unrecoverable.
Restore only into a separate, empty PostgreSQL database.
EOF
(cd "$tmp" && sha256sum database.dump keyring.json README.txt > SHA256SUMS)
tar -czf "$tmp/payload.tar.gz" -C "$tmp" database.dump keyring.json README.txt SHA256SUMS
echo "[4/5] Encrypting recovery bundle with age"
echo "Enter and confirm a strong passphrase when prompted."
age -p -o "$partial" "$tmp/payload.tar.gz"
test -s "$partial"; chmod 600 "$partial"
echo "[5/5] Publishing completed bundle"
mv -- "$partial" "$final"
echo "Encrypted backup created: $final"
echo "Store its age passphrase separately. Plaintext temporary files were removed."
