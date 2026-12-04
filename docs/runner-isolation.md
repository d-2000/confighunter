# Isolated Xray / sing-box runner — security design

## Current state

The repository has a fail-closed execution contract in `internal/runner`. It validates an engine, bounded generated JSON, one pinned globally-routable target IP/port, and hard resource ceilings. It deliberately has **no process launcher**. Constructing a runner without a concrete sandbox executor fails with `ErrSandboxUnavailable`; the worker must never fall back to `exec.Command` on the host.

The current TCP benchmark remains the only executable benchmark. This document is the required design gate before an engine process is enabled.

## Trust boundaries

1. The control-plane worker is the only component allowed to read and decrypt stored config versions. The runner receives a short-lived, authenticated, typed execution request; it never receives the database URL, keyring, encryption keys, Telegram token, Docker socket, or administrator session.
2. Raw user-supplied Xray/sing-box JSON is not passed through as process configuration. A trusted translator must generate a minimal engine config from the normalized, supported protocol model. Unknown fields, external file references, arbitrary inbounds/outbounds, routing rules, DNS overrides, plugins, scripts, and includes are rejected.
3. The runner is a separate, non-root container/process with a read-only root filesystem, no Linux capabilities, no-new-privileges, seccomp, PID/user/mount namespaces, bounded memory/CPU/PIDs, and a short wall-clock deadline. Only a private per-run tmpfs may contain the generated config. It has no host bind mounts, no Docker socket, no database access, and no keyring.
4. The runner has no general Internet route. It can reach only a narrowly-scoped egress gateway on a private internal network. Engine outbound is rewritten to a local SOCKS5 endpoint; direct egress and alternate DNS are blocked.
5. The egress gateway receives the single allowed endpoint from the authenticated request, resolves it once, rejects every non-public/special-purpose address, pins the selected IP, and permits only the exact target port. It enforces connection count, byte limits, idle timeout, and total duration. It does not expose a generic forward proxy.
6. Initial engine support is TCP-only. UDP, QUIC, WireGuard, arbitrary DNS, and proxy chaining remain rejected until a separately reviewed egress policy supports them.

## Rootless Docker constraint

The production host currently uses rootless Docker. Container flags alone are not a sufficient egress firewall: rootless networking and user-mode networking can have different enforcement properties from rootful bridge networking. Before enabling the runner, CI and a disposable host test must prove that the runner cannot bypass the egress gateway, reach host services, access Docker APIs, or reach RFC1918/link-local/metadata destinations. If the required network policy cannot be enforced under rootless Docker, the engine runner stays disabled; do not silently weaken the boundary or switch the host to rootful Docker.

## Process lifecycle

- Use fixed, pinned Xray/sing-box binary versions and constant argv templates; never a shell or config-derived argv.
- Run one benchmark per sandbox instance; no shared mutable config directory.
- Write config with restrictive permissions into ephemeral tmpfs, then unlink it after startup where supported.
- Capture only bounded, redacted diagnostic output; never persist raw config, credentials, stdout, or stderr.
- On timeout, cancellation, panic, or worker shutdown, terminate the entire process group/cgroup, wait for exit, remove the per-run filesystem, and verify no descendants remain.
- Treat engine exit, gateway rejection, timeout, malformed response, and cleanup failure as distinct coarse result codes. Cleanup failure is a sandbox health incident and blocks subsequent runs.

## Required security test matrix

- IPv4, IPv6, IPv4-mapped IPv6, DNS rebinding, mixed public/private DNS answers, alternate DNS, and metadata endpoints.
- Direct egress, proxy bypass, loopback/host gateway access, Docker socket/API access, and lateral access to PostgreSQL/control-plane services.
- Config path traversal, symlink tricks, external file references, oversized/deep JSON, unknown protocol fields, arbitrary inbound/outbound/routing injection.
- CPU, memory, process-count, file-size, connection-count, byte-count, and wall-clock exhaustion.
- Cancellation and worker crash while child processes are active; process-tree kill and temp-file cleanup verification.
- Secret redaction in logs, job metadata, API responses, and benchmark result storage.
- TCP-only policy enforcement and rejection of UDP/QUIC profiles.

## Implementation sequence

1. [x] Define a typed, bounded, fail-closed execution contract with no host-process fallback.
2. [ ] Implement and test the egress gateway with exact host/IP/port pinning.
3. [ ] Implement the runner service and authenticated worker-to-runner request protocol.
4. [ ] Build minimal Xray and sing-box configs from normalized protocol models.
5. [ ] Add the dedicated sandbox image, resource limits, namespaces, seccomp, tmpfs, and process-tree cleanup.
6. [ ] Prove egress non-bypass under the actual rootless Docker runtime.
7. [ ] Add end-to-end adversarial tests before enabling any engine benchmark job.

No production service, Docker topology, VPS, DNS, Cloudflare, or router has been changed by this work.
