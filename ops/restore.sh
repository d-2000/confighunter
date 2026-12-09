#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
if [[ $# -ne 3 ]]; then
  echo "Usage: $0 <bundle.tar.gz.age> <empty-restore-database> <new-keyring-destination>" >&2
  exit 2
fi
bundle="$1"; target_db="$2"; keyring_destination="$3"
for command in age docker jq sha256sum tar; do command -v "$command" >/dev/null || { echo "$command is required" >&2; exit 1; }; done
[[ -f "$bundle" && ! -L "$bundle" ]] || { echo "Bundle must be a regular file" >&2; exit 1; }
[[ "$target_db" =~ ^[A-Za-z_][A-Za-z0-9_]{0,62}$ ]] || { echo "Invalid restore database name" >&2; exit 1; }
[[ "$keyring_destination" == /* ]] || { echo "Keyring destination must be absolute" >&2; exit 1; }
[[ ! -e "$keyring_destination" ]] || { echo "Keyring destination exists; refusing to overwrite" >&2; exit 1; }
compose_json="$(docker compose config --format json)"
production_db="$(jq -er '.services.postgres.environment.POSTGRES_DB' <<<"$compose_json")"
active_key_id="$(jq -er '.services.server.environment.CONFIG_ENCRYPTION_ACTIVE_KEY_ID' <<<"$compose_json")"
production_url="$(jq -er '.services.migrate.environment.DATABASE_URL' <<<"$compose_json")"
[[ "$target_db" != "$production_db" ]] || { echo "Refusing to restore over configured production database" >&2; exit 1; }
tmp="$(mktemp -d)"; chmod 700 "$tmp"
cleanup() { rm -rf -- "$tmp"; }; trap cleanup EXIT
payload="$tmp/payload.tar.gz"
echo "[1/6] Decrypting bundle (age prompts for its passphrase)"
age -d -o "$payload" "$bundle"
test -s "$payload"
echo "[2/6] Validating archive entries, checksums, and keyring"
entries="$(tar -tzf "$payload")"
[[ "$(wc -l <<<"$entries")" -eq 4 ]] || { echo "Archive must contain exactly four entries" >&2; exit 1; }
while IFS= read -r entry; do
  case "$entry" in database.dump|keyring.json|README.txt|SHA256SUMS) ;; *) echo "Unexpected or unsafe archive entry: $entry" >&2; exit 1 ;; esac
done <<<"$entries"
for required in database.dump keyring.json README.txt SHA256SUMS; do
  grep -Fxq "$required" <<<"$entries" || { echo "Missing archive entry: $required" >&2; exit 1; }
done
mkdir "$tmp/unpacked"
tar -xzf "$payload" -C "$tmp/unpacked" --no-same-owner --no-same-permissions
(cd "$tmp/unpacked" && sha256sum -c SHA256SUMS)
jq -e 'type == "object" and length > 0 and all(to_entries[]; (.key|length)>0 and (.value|type)=="string" and ((.value|@base64d|length)==32))' "$tmp/unpacked/keyring.json" >/dev/null
docker compose exec -T postgres pg_restore --list - < "$tmp/unpacked/database.dump" >/dev/null
echo "[3/6] Confirming target database exists and is empty"
exists="$(docker compose exec -T postgres psql -U confighunter -d postgres -Atqc "SELECT COALESCE(pg_get_userbyid(datdba), '') FROM pg_database WHERE datname='$target_db'")"
[[ "$exists" == "confighunter" ]] || { echo "Restore database must exist and be owned by confighunter" >&2; exit 1; }
object_count="$(docker compose exec -T postgres psql -U confighunter -d "$target_db" -Atqc "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname NOT IN ('pg_catalog','information_schema') AND c.relkind IN ('r','p','v','m','S','f')")"
[[ "$object_count" == "0" ]] || { echo "Target database is not empty; refusing to restore" >&2; exit 1; }
echo "[4/6] Restoring into separate database: $target_db"
docker compose exec -T postgres pg_restore --exit-on-error --no-owner --no-privileges -U confighunter -d "$target_db" - < "$tmp/unpacked/database.dump"
echo "[5/6] Installing recovered keyring without overwriting existing files"
install -d -m 700 "$(dirname "$keyring_destination")"
install -m 600 "$tmp/unpacked/keyring.json" "$keyring_destination"
echo "[6/6] Verifying every restored encrypted Config version"
url_no_query="${production_url%%\?*}"
query=""
if [[ "$production_url" == *\?* ]]; then query="?${production_url#*\?}"; fi
url_prefix="${url_no_query%/*}"
[[ "$url_prefix" != "$url_no_query" ]] || { echo "Cannot derive restore DATABASE_URL safely" >&2; exit 1; }
restore_url="$url_prefix/$target_db$query"
DATABASE_URL="$restore_url" CONFIG_ENCRYPTION_ACTIVE_KEY_ID="$active_key_id" docker compose run --rm --no-deps --user 0:0 \\
  -e DATABASE_URL -e CONFIG_ENCRYPTION_ACTIVE_KEY_ID \\
  -v "$keyring_destination:/run/secrets/config-encryption-keys.json:ro" verify-backup
echo "Restore and cryptographic verification completed for '$target_db'."
echo "Recovered keyring: $keyring_destination"
echo "The configured production database was not modified."
