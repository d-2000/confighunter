# Isolated Xray / sing-box runner — security design

## Current state

The repository has a typed, bounded, fail-closed execution contract in `internal/runner`, an in-memory egress grant registry and TCP CONNECT relay in `internal/egress`, and an HMAC-authenticated grant issuance HTTP API. The control API verifies a timestamped request signature over method, path, nonce, and exact body digest; rejects nonce replay; returns grants with `Cache-Control: no-store`; and can only be opened through the explicit-address `ListenPrivate` helper, which rejects wildcard, DNS, link-local, and public binds.

The `cmd/egress-gateway` runtime opens separate control and data listeners. The control listener accepts only HMAC-authenticated grant issuance; the data listener accepts only bearer-protected CONNECT. Compose places these listeners on distinct internal networks. The gateway also joins the default network for outbound TCP dialing, but neither listener binds to its default-network address and no host port is published. The gateway's 32-byte HMAC key is mounted read-only from a separate file, never from the encryption keyring.

The worker-side `egress.Client` is bounded and supports HMAC-authenticated grant revocation. Revocation removes the grant and immediately terminates any active CONNECT tunnel associated with it. The runner package includes a `GrantCoordinator` that issues one pinned-target grant, passes its bearer token directly to an injected executor, and revokes it on both success and failure using a fresh bounded cleanup context.

The runner package includes the worker-side client and a private `POST /v1/run` control handler. The handler enforces `Cache-Control: no-store`, bearer-token shape, strict JSON decoding, bounded request size, and typed execution-plan limits. `cmd/runner` binds only through `egress.ListenPrivate`; `/readyz` reports unavailable while `DisabledExecutor` is configured. The worker-side control client and grant coordinator are wired behind `RUNNER_CONTROL_ENABLED`; the optional HMAC key mount remains isolated in the explicit Compose override.

**Execution is not implemented.** The runner still uses `DisabledExecutor`, so `/readyz` remains unavailable and `/v1/run` returns 503. There is no process launcher, no SOCKS5-to-CONNECT adapter, and no production executor. The isolated benchmark feature gates remain false.

## Confirmed network-boundary blocker

The current Compose runner joins both `runner_control` and `egress_data`; the worker also joins `runner_control`. Docker network membership is bidirectional. Therefore a process running in the runner network namespace can initiate connections to worker-side peers on `runner_control`. This is not a one-way control channel and is not an acceptable boundary for untrusted engine code.

**Do not run Xray/sing-box or any untrusted child process in the current runner container.** The current runner may only remain a fail-closed trusted control endpoint until the sandbox architecture described in [ADR: Isolated benchmark sandbox trust boundary](architecture/adr-runner-sandbox-boundary.md) is implemented and proven.

## Trust boundaries

1. The control-plane worker is the only component allowed to read and decrypt stored config versions. It creates a typed plan and sends only bounded run data to a trusted broker. The engine sandbox never receives the database URL, keyring, encryption keys, Telegram token, Docker socket, administrator session, or HMAC signing key.
2. Raw user-supplied Xray/sing-box JSON is not passed through as process configuration. A trusted translator must generate a minimal engine config from the normalized, supported protocol model. Unknown fields, external file references, arbitrary inbounds/outbounds, routing rules, DNS overrides, plugins, scripts, and includes are rejected.
3. The trusted broker/supervisor and the untrusted engine sandbox are separate isolation domains. The sandbox is a fresh per-run instance and must not share a network namespace or network membership with the worker, broker, or control plane.
4. The sandbox has only the network path required to reach the egress gateway data listener. It has no default, database, control, host, or Docker API route. The precise rootless runtime mechanism for enforcing this is not yet selected; see the ADR. Do not infer enforcement from Compose network declarations alone.
5. The gateway accepts CONNECT only. A short-lived bearer grant authorizes exactly one pinned public IP literal and TCP port; DNS names are rejected at this boundary. The grant limits active connections, aggregate bytes, and wall-clock duration. Revocation and expiry reject new connections. The gateway does not expose a generic forward proxy.
6. Grant issuance uses HMAC-SHA256 with a minimum 256-bit shared key, a 30-second timestamp window, a cryptographically random nonce, and a digest of the exact request body. Nonces are single-use and held in a bounded in-memory replay cache. The key is shared only by the trusted worker and gateway; it is separate from the encryption keyring and must never be mounted into the runner sandbox.
7. The HTTP control listener must be opened with `egress.ListenPrivate`, which accepts only explicit loopback or private/ULA IP literals. It rejects wildcard and public binds. Production wiring must keep this listener inaccessible from the sandbox and public interface.
8. The worker-side runner control client requires an explicit private/loopback IP literal and does not follow redirects. Its HTTP request carries the grant in a header only. The control handler validates token structure but does not claim that the grant is live; the sandbox must prove the grant by opening the pinned-target CONNECT through the gateway and enforce one-run/one-grant use. The token must never be persisted or logged.
9. Initial engine support is TCP-only. UDP, QUIC, WireGuard, arbitrary DNS, and proxy chaining remain rejected until a separately reviewed egress policy supports them.

## Rootless Docker constraint

The production host uses rootless Docker. Container flags alone are not a sufficient egress firewall: rootless networking and user-mode networking can have different enforcement properties from rootful bridge networking. A diagnostic probe or successful CI run is not sandbox certification. Before enabling the runner, disposable-host adversarial tests against the exact selected runtime and final topology must prove denial of control-plane lateral access, direct egress, host services, Docker API/socket, metadata, alternate DNS, and RFC1918/link-local destinations while allowing only the intended gateway data path.

The Docker socket must never be mounted into the engine sandbox. A broker-side Docker API integration is also not approved by this document: any launcher with daemon access becomes a highly trusted component and must have a separately reviewed narrow API and threat model. Do not silently weaken the boundary or switch the host to rootful Docker. If the required policy cannot be enforced under rootless Docker, engine execution stays disabled.

## Process lifecycle requirements

- Use fixed, digest-pinned Xray/sing-box binaries and constant argv templates; never a shell or config-derived argv.
- Run one benchmark per disposable sandbox instance; no shared mutable config directory.
- Write config with restrictive permissions into ephemeral tmpfs, then unlink it after startup where supported.
- Capture only bounded, redacted diagnostic output; never persist raw config, credentials, stdout, or stderr.
- On timeout, cancellation, panic, or worker shutdown, terminate and remove the entire sandbox, including all descendants; verify cleanup before another run.
- Treat engine exit, gateway rejection, timeout, malformed response, and cleanup failure as distinct coarse result codes. Cleanup failure is a sandbox health incident and blocks subsequent runs.
- The worker-side grant coordinator must revoke on every exit path with a fresh bounded cleanup context; grant expiry remains the final safety bound if the control plane is unreachable.

## Required security test matrix

- IPv4, IPv6, IPv4-mapped IPv6, DNS rebinding, mixed public/private DNS answers, alternate DNS, and metadata endpoints.
- Direct egress, proxy bypass, loopback/host gateway access, Docker socket/API access, and lateral access to PostgreSQL/control-plane services.
- Config path traversal, symlink tricks, external file references, oversized/deep JSON, unknown protocol fields, arbitrary inbound/outbound/routing injection.
- CPU, memory, process-count, file-size, connection-count, byte-count, and wall-clock exhaustion.
- Cancellation and worker crash while child processes are active; full sandbox/process-tree termination and temporary-config cleanup verification.
- Secret redaction in logs, job metadata, API responses, and benchmark result storage.
- TCP-only policy enforcement and rejection of UDP/QUIC profiles.

## Implementation sequence

1. [x] Define a typed, bounded, fail-closed execution contract with no host-process fallback.
2. [x] Implement the in-memory grant registry and TCP CONNECT relay core with pinned target, revocation, and resource ceilings.
3. [x] Add HMAC-authenticated grant issuance and revocation, replay protection, an explicit private-listener bind helper, separate control-only/data-only HTTP handlers, and a bounded typed client.
4. [x] Add the gateway runtime with split private listeners, separate HMAC key file, and isolated Compose control/data networks.
5. [x] Add the fail-closed isolated benchmark worker dispatch boundary with strict ID-only payload validation, a database-backed restricted JSON plan builder, public DNS validation and target pinning, and an idempotent metadata-only result writer. URI configs and advanced engine settings are rejected until separately translated and reviewed.
6. [x] Add a separately gated admin API producer, durable queue payload containing only config/run IDs, audit event, profile migration, and admin-console action. The enqueue feature flag defaults to false.
7. [x] Add the fail-closed runner control HTTP handler and private `cmd/runner` entrypoint; execution remains disabled.
8. [x] Document the target broker/sandbox trust boundary and record that the current shared runner-control network is an isolation blocker.
9. [ ] Select and threat-model a rootless runtime mechanism that creates ephemeral sandboxes without exposing the Docker socket to application or engine containers.
10. [ ] Prove the final sandbox cannot reach worker/control-plane peers, host services, Docker API, metadata, alternate DNS, or private/link-local targets; permit only the egress gateway data path.
11. [ ] Implement the SOCKS5-to-CONNECT adapter inside the disposable sandbox and prove direct-egress denial.
12. [ ] Implement the trusted broker/supervisor lifecycle, bounded config/result handoff, per-run cleanup, and full sandbox termination.
13. [ ] Complete protocol translation for URI, TLS, transport, and advanced options. The current translator supports only a restricted plain-TCP JSON subset; unsupported settings must continue to fail closed.
14. [ ] Add end-to-end adversarial tests before enabling any engine benchmark job.

The isolated enqueue feature flag and `RUNNER_CONTROL_ENABLED` both default to false. No production service, Docker topology, VPS, DNS, Cloudflare, or router is changed by this design work.


## Ephemeral sandbox topology probe

The diagnostic in `ops/test-rootless-ephemeral-sandbox.sh` models the proposed network split on a disposable Rootless Docker daemon:

- The worker and trusted broker stand-ins are attached only to a private control network.
- The egress gateway stand-in is attached to the dedicated internal data network.
- The disposable sandbox is attached to the data network only; the script asserts that it has exactly one network attachment.
- The sandbox must reach the gateway data listener, but must not reach either control-plane peer or open direct public TCP connections.
- The probe also asserts a read-only root filesystem, dropped capabilities, no-new-privileges, no bind mounts, and basic resource limits.

This is a topology feasibility probe, not proof of complete isolation. It does not establish host/metadata/Docker API/alternate DNS/IPv6 denial, DNS-rebinding resistance, full process-tree cleanup, or a secure broker-to-runtime API. The workflow is manual and requires a disposable self-hosted runner labelled `rootless-docker`. Do not enable engine execution based on this probe alone.
