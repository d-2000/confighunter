#!/usr/bin/env bash
set -Eeuo pipefail

if [[ $# -ne 1 ]]; then
  echo "Usage: $0 <keyring.json>" >&2
  exit 2
fi

keyring="$1"
[[ -f "$keyring" && ! -L "$keyring" ]] || {
  echo "Keyring must be a regular non-symlink file" >&2
  exit 1
}

jq -e 'type == "object" and length > 0 and all(to_entries[]; (.key|type)=="string" and (.key|length)>0 and (.value|type)=="string")' "$keyring" >/dev/null

while IFS= read -r encoded_key; do
  decoded_size="$(printf '%s' "$encoded_key" | base64 -d | wc -c)"
  decoded_size="${decoded_size//[[:space:]]/}"
  if [[ "$decoded_size" != "32" ]]; then
    echo "Every keyring value must decode to exactly 32 bytes" >&2
    exit 1
  fi
done < <(jq -r '.[]' "$keyring")
