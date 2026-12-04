# ADR: Isolated benchmark sandbox trust boundary

- Status: accepted as the **target security boundary**; runtime implementation mechanism remains unresolved
- Date: 2026-12-04
- Scope: isolated Xray / sing-box benchmark execution under Rootless Docker

## Context

The current Compose topology places the long-lived `runner` service on both `runner_control` and `egress_data`. The worker also joins `runner_control`. Docker networks are bidirectional: network membership lets a process initiate connections to peers on that network. Therefore, placing an untrusted engine process inside the current runner container would give that process a network path to worker-side control-plane peers.

The current runner is intentionally fail-closed and uses `DisabledExecutor`. The isolated benchmark feature flags remain false. The existing topology is a control-contract foundation, not a safe engine sandbox.

## Security decision

**A trusted control broker and an untrusted per-run execution sandbox must be separate isolation domains.** An engine process must never share a network namespace or network membership with the worker/control plane.

The target logical topology is:

```text
Worker (trusted control plane)
        |
        | authenticated, bounded run request
        v
Trusted Runner Broker / Supervisor
        |
        | create one disposable sandbox; pass one-run inputs
        v
Ephemeral Engine Sandbox (untrusted)
        |
        | only permitted network destination
        v
Egress Gateway data listener
        |
        | one short-lived CONNECT grant, pinned public IP:port
        v
Target endpoint
```

The broker is trusted infrastructure. Xray/sing-box, their configuration parser, and every process running in the sandbox are untrusted.

### Required properties of the execution sandbox

Each benchmark run gets a fresh, disposable sandbox with all of these properties:

- It joins only the dedicated egress-data path needed to reach the gateway data listener. It has no `runner_control`, `egress_control`, default, database, or host network membership.
- It has no route to the worker, API, PostgreSQL, broker control listener, host services, Docker API/socket, or other containers.
- It receives no database URL, encryption keyring, egress HMAC key, Telegram token, admin credential, or long-lived service credential.
- It receives only a minimal generated engine configuration and a single short-lived, one-use bearer grant. The grant is never persisted or logged.
- It cannot choose its own command, arguments, mounts, capabilities, devices, network attachments, DNS resolver, or image. Those are fixed by the trusted supervisor.
- It runs one benchmark, with a pinned image/binary digest, non-root UID, read-only root filesystem, no capabilities, no-new-privileges, bounded tmpfs, CPU, memory, PIDs, file size, connections, bytes, and wall-clock duration.
- It has no host bind mounts, privileged mode, host PID/IPC/network namespace, or runtime socket.
- Completion, timeout, cancellation, crash, or worker shutdown causes the entire sandbox and all descendants to be terminated and removed. Cleanup failure marks the execution facility unhealthy and blocks subsequent runs.

### Broker responsibilities

The broker remains on the trusted side of the boundary. It:

1. Accepts only authenticated, bounded requests from the worker.
2. Receives identifiers and a typed plan; it never accepts arbitrary shell commands or arbitrary container options.
3. Obtains or coordinates one pinned-target, short-lived egress grant.
4. Creates a single-run sandbox from a fixed, digest-pinned image and fixed security profile.
5. Supplies the generated config through a private, ephemeral channel (prefer a bounded tmpfs/config handoff, not a network listener exposed to the sandbox).
6. Collects only bounded exit status and redacted diagnostic metadata.
7. Revokes the grant and destroys the sandbox on every exit path.

The sandbox must not be able to initiate a connection back to the broker. Results should flow through the supervisor/runtime's bounded wait/exit-status mechanism, not through a control-plane network interface exposed to the engine process.

## Runtime mechanism: deliberately not selected yet

The logical trust boundary is accepted, but this ADR does **not** authorize a runtime implementation. The following options require a separate threat-model and disposable-host validation:

1. **Trusted host-side launcher with a narrow request API.** It could create ephemeral containers through the existing rootless daemon while keeping the Docker socket outside all application and sandbox containers. The launcher would be a highly privileged part of the trusted computing base relative to the application: compromise of its daemon access could control every container and access deploy-user resources. A narrow API must validate a closed schema and fixed policy; it must not proxy arbitrary Docker API calls.
2. **Dedicated rootless daemon under a separate unprivileged OS account.** This reduces the blast radius of that daemon's credentials, but its networking must be connected to the egress gateway without creating a route to the control plane or exposing host services. Cross-daemon network connectivity is not assumed to work and must be demonstrated.
3. **A stronger VM/microVM boundary.** This may provide a clearer isolation boundary but has unresolved compatibility, resource, and operational costs on the current VPS. Do not assume hardware virtualization is available.

A Docker socket mounted into the runner, broker application container, or engine sandbox is **not an acceptable shortcut**. The engine sandbox must never receive it. Do not solve this by switching the production host to rootful Docker, using host networking, or publishing the gateway publicly.

## Required proof before implementing or enabling an engine

A disposable host must run adversarial tests against the exact selected runtime and final topology. The tests must demonstrate all of the following:

- The sandbox can reach the intended gateway data listener and complete only a valid, one-use CONNECT grant.
- The sandbox cannot reach the broker, worker, API, PostgreSQL, other containers, host loopback/services, Docker API/socket, or host gateway services.
- Direct IPv4/IPv6 egress, alternate DNS, UDP/QUIC, proxy bypass, RFC1918, loopback, link-local, and cloud metadata destinations are denied.
- DNS rebinding and mixed public/private DNS answers cannot escape the pinned public target.
- The sandbox cannot add interfaces, attach networks, create privileged containers, access devices, or modify its security profile.
- Resource ceilings and wall-clock deadlines are enforced; cancellation kills the full process tree/container.
- No config, credentials, grant token, or raw engine output leaks into logs, queue payloads, API responses, or persisted results.
- Failure to create, inspect, stop, revoke, or remove a sandbox fails closed and prevents the next run until cleanup is verified.

A green Go CI run, a Compose config assertion, or a basic network probe alone is not this proof.

## Consequences

- The current long-lived runner control service remains a control-plane component only and must continue using `DisabledExecutor`.
- The current shared `runner_control` network must not be used by any process that executes untrusted engine code.
- The SOCKS5-to-CONNECT adapter and process supervisor are deferred until the runtime mechanism and network boundary are proven.
- Both isolated benchmark feature gates remain false. No deployment, VPS change, or router change is implied by this ADR.
