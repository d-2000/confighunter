#!/usr/bin/env bash
# Probe the proposed per-run sandbox topology on a disposable Rootless Docker host.
# This validates network attachment behavior only; it is not sandbox certification.
set -euo pipefail

if ! docker info --format '{{json .SecurityOptions}}' | grep -qi rootless; then
  echo "ERROR: this test requires a Rootless Docker daemon" >&2
  exit 2
fi

suffix="ch-ephemeral-sandbox-$$"
data_net="${suffix}-data"
control_net="${suffix}-control"
gateway="${suffix}-gateway"
worker="${suffix}-worker"
broker="${suffix}-broker"
sandbox="${suffix}-sandbox"

cleanup() {
  docker rm -f "$sandbox" "$broker" "$worker" "$gateway" >/dev/null 2>&1 || true
  docker network rm "$control_net" "$data_net" >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker network create --internal --subnet 172.31.0.0/24 "$data_net" >/dev/null
docker network create --internal --subnet 172.32.0.0/24 "$control_net" >/dev/null

# The gateway is the only service intentionally shared with the sandbox network.
docker run -d --name "$gateway" --network "$data_net" --ip 172.31.0.2 \
  busybox:1.37.0 sh -c 'mkdir -p /www && printf gateway-data-plane >/www/index.html && httpd -f -p 18081 -h /www' >/dev/null

# Trusted control-plane peers live only on the separate control network.
docker run -d --name "$worker" --network "$control_net" --ip 172.32.0.2 \
  busybox:1.37.0 sh -c 'mkdir -p /www && printf worker-control-plane >/www/index.html && httpd -f -p 18080 -h /www' >/dev/null
docker run -d --name "$broker" --network "$control_net" --ip 172.32.0.3 \
  busybox:1.37.0 sh -c 'mkdir -p /www && printf trusted-broker >/www/index.html && httpd -f -p 18080 -h /www' >/dev/null

# Model a disposable engine sandbox: one network, no host bind mounts, non-root,
# read-only, no capabilities, no-new-privileges, and bounded basic resources.
docker run -d --name "$sandbox" --network "$data_net" --user 65532:65532 \
  --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  --pids-limit 32 --memory 128m --cpus 0.5 \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=8m \
  busybox:1.37.0 sleep 300 >/dev/null

# Fail if the sandbox has any network attachment other than the data network.
attached="$(docker inspect --format '{{range $name, $value := .NetworkSettings.Networks}}{{$name}}{{"\n"}}{{end}}' "$sandbox" | sed '/^$/d')"
if [ "$attached" != "$data_net" ]; then
  echo "FAIL: sandbox network attachments are not limited to egress-data: $attached" >&2
  exit 1
fi
echo "PASS: sandbox has exactly one network attachment (egress-data)"

# The intended gateway data listener must be reachable.
docker exec "$sandbox" wget -T 3 -qO- http://172.31.0.2:18081 | grep -qx gateway-data-plane
echo "PASS: sandbox can reach the egress gateway data listener"

# Neither worker nor broker control-plane peers may be reachable.
for target in "172.32.0.2:18080" "172.32.0.3:18080"; do
  if docker exec "$sandbox" wget -T 3 -qO- "http://$target" >/dev/null 2>&1; then
    echo "FAIL: sandbox reached a trusted control-plane peer at $target" >&2
    exit 1
  fi
done
echo "PASS: sandbox cannot reach worker or broker control peers"

# The internal data network must not provide a direct public egress bypass.
if docker exec "$sandbox" nc -z -w 3 1.1.1.1 443 >/dev/null 2>&1; then
  echo "FAIL: sandbox can open direct public TCP egress" >&2
  exit 1
fi
echo "PASS: direct public TCP egress is blocked"

# Assert basic container hardening requested by the ADR.
readonly_root="$(docker inspect --format '{{.HostConfig.ReadonlyRootfs}}' "$sandbox")"
cap_drop="$(docker inspect --format '{{join .HostConfig.CapDrop ","}}' "$sandbox")"
security_opt="$(docker inspect --format '{{json .HostConfig.SecurityOpt}}' "$sandbox")"
bind_mounts="$(docker inspect --format '{{range .Mounts}}{{if eq .Type "bind"}}bind{{end}}{{end}}' "$sandbox")"
if [ "$readonly_root" != "true" ] || [ "$cap_drop" != "ALL" ] || \
   [[ "$security_opt" != *"no-new-privileges:true"* ]] || [ -n "$bind_mounts" ]; then
  echo "FAIL: sandbox hardening or host-bind-mount assertion failed" >&2
  exit 1
fi
echo "PASS: read-only root, dropped capabilities, no-new-privileges, and no host bind mounts"

echo "Diagnostic completed. This does NOT prove host, metadata, Docker API, alternate DNS, or IPv6 isolation."
echo "Do not enable isolated execution based on this probe alone."
