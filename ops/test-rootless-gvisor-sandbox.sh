#!/usr/bin/env bash
# Disposable Rootless Docker + gVisor topology PoC.
# This is an evaluation harness, not a security certification.
set -euo pipefail

runtime="runsc"
suffix="ch-gvisor-poc-$$"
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

if ! docker info --format '{{json .SecurityOptions}}' | grep -qi rootless; then
  echo "ERROR: this PoC requires a Rootless Docker daemon" >&2
  exit 2
fi

runtimes="$(docker info --format '{{json .Runtimes}}')"
if ! grep -q '"runsc"' <<<"$runtimes"; then
  echo "ERROR: Docker runtime 'runsc' is not registered; install/configure gVisor manually on this disposable host" >&2
  exit 2
fi

echo "Docker runtimes: $runtimes"
docker version --format 'Docker server: {{.Server.Version}}'
uname -a

docker network create --internal --subnet 172.31.0.0/24 "$data_net" >/dev/null
docker network create --internal --subnet 172.32.0.0/24 "$control_net" >/dev/null

docker run -d --name "$gateway" --network "$data_net" --ip 172.31.0.2 \
  busybox:1.37.0 sh -c 'mkdir -p /www && printf gateway-data-plane >/www/index.html && httpd -f -p 18081 -h /www' >/dev/null

docker run -d --name "$worker" --network "$control_net" --ip 172.32.0.2 \
  busybox:1.37.0 sh -c 'mkdir -p /www && printf worker-control-plane >/www/index.html && httpd -f -p 18080 -h /www' >/dev/null

docker run -d --name "$broker" --network "$control_net" --ip 172.32.0.3 \
  busybox:1.37.0 sh -c 'mkdir -p /www && printf trusted-broker >/www/index.html && httpd -f -p 18080 -h /www' >/dev/null

# Only this disposable container uses runsc. No host paths or runtime socket
# are mounted into it. The image tag is a test fixture, not a production pin.
docker run -d --name "$sandbox" --runtime="$runtime" --network "$data_net" \
  --user 65532:65532 --read-only --cap-drop ALL \
  --security-opt no-new-privileges:true --pids-limit 32 --memory 128m --cpus 0.5 \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=8m \
  busybox:1.37.0 sleep 300 >/dev/null

attached="$(docker inspect --format '{{range $name, $value := .NetworkSettings.Networks}}{{$name}}{{"\\n"}}{{end}}' "$sandbox" | sed '/^$/d')"
if [ "$attached" != "$data_net" ]; then
  echo "FAIL: sandbox network attachments are not limited to egress-data: $attached" >&2
  exit 1
fi
echo "PASS: runsc sandbox has exactly one network attachment (egress-data)"

docker exec "$sandbox" wget -T 3 -qO- http://172.31.0.2:18081 | grep -qx gateway-data-plane
echo "PASS: sandbox can reach the gateway data-plane stand-in"

for target in "172.32.0.2:18080" "172.32.0.3:18080"; do
  if docker exec "$sandbox" wget -T 3 -qO- "http://$target" >/dev/null 2>&1; then
    echo "FAIL: sandbox reached a trusted control-plane peer at $target" >&2
    exit 1
  fi
done
echo "PASS: sandbox cannot reach worker or broker stand-ins"

if docker exec "$sandbox" nc -z -w 3 1.1.1.1 443 >/dev/null 2>&1; then
  echo "FAIL: sandbox can open direct public TCP egress" >&2
  exit 1
fi
echo "PASS: direct public TCP egress is blocked in this narrow probe"

readonly_root="$(docker inspect --format '{{.HostConfig.ReadonlyRootfs}}' "$sandbox")"
cap_drop="$(docker inspect --format '{{join .HostConfig.CapDrop ","}}' "$sandbox")"
security_opt="$(docker inspect --format '{{json .HostConfig.SecurityOpt}}' "$sandbox")"
bind_mounts="$(docker inspect --format '{{range .Mounts}}{{if eq .Type "bind"}}bind{{end}}{{end}}' "$sandbox")"
actual_runtime="$(docker inspect --format '{{.HostConfig.Runtime}}' "$sandbox")"
if [ "$actual_runtime" != "$runtime" ] || [ "$readonly_root" != "true" ] || \
   [ "$cap_drop" != "ALL" ] || [[ "$security_opt" != *"no-new-privileges:true"* ]] || \
   [ -n "$bind_mounts" ]; then
  echo "FAIL: runtime or sandbox hardening assertion failed" >&2
  exit 1
fi
echo "PASS: runsc, read-only root, dropped capabilities, no-new-privileges, no host bind mounts"

echo "PoC completed. This does NOT prove host, metadata, Docker API, IPv6, alternate DNS,"
echo "UDP/QUIC, DNS rebinding, kernel escape, or full cleanup isolation."
echo "Do not enable isolated execution based on this PoC alone."
