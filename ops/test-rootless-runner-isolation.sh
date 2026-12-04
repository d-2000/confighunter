#!/usr/bin/env bash
# Disposable Rootless Docker network probe for the isolated runner boundary.
# This is a diagnostic gate, not an assertion that the current topology is safe.
set -euo pipefail

if ! docker info --format '{{json .SecurityOptions}}' | grep -qi rootless; then
  echo "ERROR: this test requires a Rootless Docker daemon" >&2
  exit 2
fi

suffix="ch-runner-isolation-$$"
data_net="${suffix}-data"
control_net="${suffix}-control"
gateway="${suffix}-gateway"
peer="${suffix}-control-peer"
probe="${suffix}-probe"

cleanup() {
  docker rm -f "$probe" "$peer" "$gateway" >/dev/null 2>&1 || true
  docker network rm "$control_net" "$data_net" >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker network create --internal --subnet 172.31.0.0/24 "$data_net" >/dev/null
docker network create --internal --subnet 172.32.0.0/24 "$control_net" >/dev/null

# These stand-ins model the two peers currently visible to the runner:
# the egress data listener and a service on the shared runner-control network.
docker run -d --name "$gateway" --network "$data_net" --ip 172.31.0.2 \
  busybox:1.37.0 sh -c 'mkdir -p /www && printf gateway-data-plane >/www/index.html && httpd -f -p 18081 -h /www' >/dev/null
docker run -d --name "$peer" --network "$control_net" --ip 172.32.0.2 \
  busybox:1.37.0 sh -c 'mkdir -p /www && printf runner-control-peer >/www/index.html && httpd -f -p 18080 -h /www' >/dev/null

docker run -d --name "$probe" --network "$data_net" busybox:1.37.0 sleep 300 >/dev/null
docker network connect --ip 172.32.0.3 "$control_net" "$probe"

# The runner must be able to reach the egress data plane.
docker exec "$probe" wget -T 3 -qO- http://172.31.0.2:18081 | grep -qx gateway-data-plane
echo "PASS: runner can reach the egress data-plane peer"

# Direct public TCP egress must be blocked by an internal network.
if docker exec "$probe" nc -z -w 3 1.1.1.1 443 >/dev/null 2>&1; then
  echo "FAIL: runner network can open direct public TCP egress" >&2
  exit 1
fi
echo "PASS: direct public TCP egress is blocked"

# IMPORTANT: Docker bridge networks are bidirectional. Since the current
# runner joins runner_control alongside the worker, a process in that network
# can initiate connections to peers on runner_control. Record this as a
# confirmed isolation gap instead of pretending the boundary is one-way.
if docker exec "$probe" wget -T 3 -qO- http://172.32.0.2:18080 | grep -qx runner-control-peer; then
  echo "BLOCKER: runner can initiate traffic to a runner-control peer."
  echo "BLOCKER: current Compose topology is not sufficient to isolate an engine process."
else
  echo "INFO: runner-control peer was not reachable in this runtime."
fi

echo "Diagnostic completed. A PASS here does NOT authorize enabling isolated execution."
