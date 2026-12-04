# Isolated Xray / sing-box runner — security design

## Current state

The repository has a typed, bounded, fail-closed execution contract in `internal/runner`, an in-memory egress grant registry and TCP CONNECT relay in `internal/egress`, and an HMAC-authenticated grant issuance HTTP API. The control API verifies a timestamped request signature over method, path, nonce, and exact body digest; rejects nonce replay; returns grants with `Cache-Control: no-store`; and can only be opened through the explicit-address `ListenPrivate` helper, which rejects wildcard, DNS, link-local, and public binds.

The `cmd/egress-gateway` runtime now opens separate control and data listeners. The control listener accepts only HMAC-authenticated grant issuance; the data listener accepts only bearer-protected CONNECT. Compose places these listeners on distinct internal networks: the worker joins only the control network, while a future runner will join only the data network. The gateway also joins the default network for outbound TCP dialing, but neither listener binds to its default-network address and no host port is published. The gateway's 32-byte HMAC key is mounted read-only from a separate file, never from the encryption keyring.

The worker-side `egress.Client` exists and is bounded, including HMAC-authenticated grant revocation at `POST /v1/grants/revoke`. Revocation removes the grant and immediately terminates any active CONNECT tunnel associated with it. The runner package includes a `GrantCoordinator` that issues one pinned-target grant, passes its bearer token directly to an injected executor, and revokes it on both success and failure using a fresh bounded cleanup context.

The runner package now also includes a bounded HTTP control client implementing `GrantExecutor`. It accepts only an explicit loopback/private IP-literal HTTP endpoint, refuses redirects, sends the bearer grant only in the `Authorization` header, bounds request/response sizes, strictly validates the response, and redacts transport errors. The transport is a client-side contract only: no runner HTTP service is deployed or wired into the worker yet. No production executor is configured, and no engine benchmark job is enabled.

There is deliberately **no process launcher**. Constructing a runner without a concrete sandbox executor fails with `ErrSandboxUnavailable`; the worker must never fall back to `exec.Command` on the host. The current TCP benchmark remains the only executable benchmark.

## Trust boundaries

1. The control-plane worker is the only component allowed to read and decrypt stored config versions. The runner receives a short-lived, authenticated, typed execution request; it never receives the database URL, keyring, encryption keys, Telegram token, Docker socket, or administrator session.
2. Raw user-supplied Xray/sing-box JSON is not passed through as process configuration. A trusted translator must generate a minimal engine config from the normalized, supported protocol model. Unknown fields, external file references, arbitrary inbounds/outbounds, routing rules, DNS overrides, plugins, scripts, and includes are rejected.
3. The runner is a separate, non-root container/process with a read-only root filesystem, no Linux capabilities, no-new-privileges, seccomp, PID/user/mount namespaces, bounded memory/CPU/PIDs, and a short wall-clock deadline. Only a private per-run tmpfs may contain the generated config. It has no host bind mounts, no Docker socket, no database access, and no keyring.
4. The runner has no general Internet route. It can reach only the data listener on the egress gateway through its dedicated internal network. Engine outbound is configured to a local SOCKS5-to-CONNECT adapter; direct egress and alternate DNS are blocked.
5. The gateway accepts CONNECT only. A short-lived bearer grant authorizes exactly one pinned public IP literal and TCP port; DNS names are rejected at this boundary. The grant limits active connections, aggregate bytes, and wall-clock duration. Revocation and expiry reject new connections. The gateway does not expose a generic forward proxy.
6. Grant issuance uses HMAC-SHA256 with a minimum 256-bit shared key, a 30-second timestamp window, a cryptographically random nonce, and a digest of the exact request body. Nonces are single-use and held in a bounded in-memory replay cache. The key is shared only by the trusted worker and gateway; it is separate from the encryption keyring and must never be mounted into the runner.
7. The HTTP control listener must be opened with `egress.ListenPrivate`, which accepts only explicit loopback or private/ULA IP literals. It rejects wildcard and public binds. Production wiring must still place the listener on a dedicated private network and keep it inaccessible from the public interface.
8. The runner control client also requires an explicit private/loopback IP literal and does not follow redirects. Its HTTP request carries the grant in a header only. The runner control service must bind only to a dedicated private interface, authenticate the grant against the gateway's live grant state, enforce one-run/one-grant use, and never persist or log the token.
9. The gateway core uses an injectable dialer for deterministic tests. Initial engine support is TCP-only. UDP, QUIC, WireGuard, arbitrary DNS, and proxy chaining remain rejected until a separately reviewed egress policy supports them.

## Rootless Docker constraint

The production host currently uses rootless Docker. Container flags alone are not a sufficient egress firewall: rootless networking and user-mode networking can have different enforcement properties from rootful bridge networking. Before enabling the runner, CI and a disposable host test must prove that the runner cannot bypass the egress gateway, reach host services, access Docker APIs, or reach RFC1918/link-local/metadata destinations. The Compose network separation is a topology foundation, not proof of enforcement. If the required network policy cannot be enforced under rootless Docker, the engine runner stays disabled; do not silently weaken the boundary or switch the host to rootful Docker.

## Process lifecycle

- Use fixed, pinned Xray/sing-box binary versions and constant argv templates; never a shell or config-derived argv.
- Run one benchmark per sandbox instance; no shared mutable config directory.
- Write config with restrictive permissions into ephemeral tmpfs, then unlink it after startup where supported.
- Capture only bounded, redacted diagnostic output; never persist raw config, credentials, stdout, or stderr.
- On timeout, cancellation, panic, or worker shutdown, terminate the entire process group/cgroup, wait for exit, remove the per-run filesystem, and verify no descendants remain.
- Treat engine exit, gateway rejection, timeout, malformed response, and cleanup failure as distinct coarse result codes. Cleanup failure is a sandbox health incident and blocks subsequent runs.
- The worker-side grant coordinator must revoke on every exit path with a fresh bounded cleanup context; grant expiry remains the final safety bound if the control plane is unreachable.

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
2. [x] Implement the in-memory grant registry and TCP CONNECT relay core with pinned target, revocation, and resource ceilings.
3. [x] Add HMAC-authenticated grant issuance and revocation, replay protection, an explicit private-listener bind helper, separate control-only/data-only HTTP handlers, and a bounded typed client.
4. [x] Add the gateway runtime with split private listeners, separate HMAC key file, and isolated Compose control/data networks.
5. [ ] Wire the grant coordinator and runner control transport into worker benchmark lifecycle. The coordinator and client primitives exist; worker/job integration remains pending.
6. [ ] Implement the runner control service and one-run/one-grant validation.
7. [ ] Implement the SOCKS5 adapter inside the sandbox and prove direct-egress denial.
8. [ ] Implement runner process lifecycle supervisor.
9. [ ] Build minimal Xray and sing-box configs from normalized protocol models.
10. [ ] Add the dedicated sandbox image, resource limits, namespaces, seccomp, tmpfs, and process-tree cleanup.
11. [ ] Prove egress non-bypass under the actual rootless Docker runtime.
12. [ ] Add end-to-end adversarial tests before enabling any engine benchmark job.

No production service, Docker topology, VPS, DNS, Cloudflare, or router has been changed by this repository work.
