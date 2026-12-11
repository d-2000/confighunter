#!/usr/bin/env bash
set -Eeuo pipefail

root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
mkdir -p "$root/bin" "$root/home"
chmod 700 "$root/home"

printf '%s\n' '{"test-key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}' > "$root/keyring.json"
chmod 600 "$root/keyring.json"

cat > "$root/compose.json" <<JSON
{"services":{"server":{"volumes":[{"source":"$root/keyring.json","target":"/run/secrets/config-encryption-keys.json"}]},"postgres":{"environment":{"POSTGRES_DB":"confighunter"}}}}
JSON

cat > "$root/bin/docker" <<'SH'
#!/usr/bin/env bash
set -Eeuo pipefail
case "$*" in
  "compose config --format json")
    cat "$COMPOSE_FIXTURE"
    ;;
  *"exec -T server cat /run/secrets/config-encryption-keys.json"*)
    destination="${@: -1}"
    cp -- "$KEYRING_FIXTURE" "$destination"
    ;;
  *"pg_isready"*)
    exit 0
    ;;
  *"pg_dump"*)
    printf 'fake-postgresql-custom-format-dump\n'
    ;;
  *"pg_restore --list"*)
    for arg in "$@"; do
      if [[ "$arg" == "-" ]]; then
        echo "pg_restore received an invalid '-' filename argument" >&2
        exit 91
      fi
    done
    cat >/dev/null
    ;;
  *)
    echo "Unexpected docker invocation: $*" >&2
    exit 92
    ;;
esac
SH
chmod +x "$root/bin/docker"

cat > "$root/bin/age" <<'SH'
#!/usr/bin/env bash
set -Eeuo pipefail
[[ "$1" == "-p" && "$2" == "-o" && -n "$3" && -f "$4" ]]
printf 'fake-age-encrypted-output\n' > "$3"
SH
chmod +x "$root/bin/age"

export HOME="$root/home"
export PATH="$root/bin:$PATH"
export COMPOSE_FIXTURE="$root/compose.json"
export KEYRING_FIXTURE="$root/keyring.json"
unset GITHUB_WORKSPACE || true

bash ops/backup.sh </dev/null

backup_dir="$HOME/.local/state/confighunter/backups"
backup_file="$(find "$backup_dir" -maxdepth 1 -type f -name '*.tar.gz.age' -print -quit)"
test -n "$backup_file"
test "$(stat -c '%a' "$backup_dir")" = "700"
test "$(stat -c '%a' "$backup_file")" = "600"
test ! -e "$backup_file.partial"
if find "$backup_dir" -maxdepth 1 -type d -name '.confighunter-backup.*' -print -quit | grep -q .; then
  echo "Backup temporary directory was not cleaned up" >&2
  exit 1
fi

echo "Backup pg_restore stdin and rootless keyring-copy validation test passed"
