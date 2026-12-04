# Egress gateway runtime

## Purpose and current boundary

The `egress-gateway` Compose service hosts two distinct HTTP listeners in one process:

- Control: `172.30.0.2:8091`, reachable by the worker through the internal `egress_control` network. It accepts only HMAC-authenticated `POST /v1/grants`.
- Data: `172.31.0.2:8092`, reachable only by services attached to the internal `egress_data` network. It accepts only bearer-protected HTTP CONNECT requests.

The gateway also joins Compose's default network to dial the one pinned public IP/port authorized by each grant. It publishes no host ports. The worker is attached to the control network, not the data network. A future runner must be attached only to the data network and must not join the default, database, or control networks.

The Compose topology now includes a fail-closed runner service. It joins only the dedicated internal `runner_control` network and the internal `egress_data` network; it has no default-network, database, or egress-control attachment, no host-published port, no keyring, and no HMAC key. The worker is now attached to `runner_control` and can be configured to construct the HMAC grant client, runner client, and in-memory grant coordinator. This transport is opt-in via `RUNNER_CONTROL_ENABLED=true` (default false). It is exposed to internal application code but is not yet invoked by queued benchmark jobs. The runner uses `DisabledExecutor`, so readiness remains unavailable and every execution request returns 503; coordinator calls therefore fail closed and revoke their short-lived grant.

This topology is a separation foundation, not proof that rootless Docker enforces the intended boundary. Direct-egress denial, host/private/metadata isolation, and access restrictions must still be verified adversarially on the actual rootless runtime before any executor is enabled.

## HMAC key file

The gateway requires a separate raw 32-byte HMAC key. Do not reuse the encryption keyring, a database password, or any other application secret. The key is mounted read-only at `/run/secrets/egress-hmac.key`; the runtime rejects symlinks, non-regular files, group/other-readable files, and files that are not exactly 32 bytes.

On the current Rootless Docker VPS, the host mapping for container UID/GID `65532:65532` is `165531:165531`. After the `secrets` directory has been created as described in [production operations](production.md), create the key without displaying it:

```sh
sudo python3 - <<'PY'
import os, secrets
path = "/home/deploy/.config/confighunter/secrets/egress-hmac.key"
fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o400)
with os.fdopen(fd, "wb") as f:
    f.write(secrets.token_bytes(32))
print("Created a 32-byte egress HMAC key.")
PY
sudo chown 165531:165531 /home/deploy/.config/confighunter/secrets/egress-hmac.key
sudo chmod 0400 /home/deploy/.config/confighunter/secrets/egress-hmac.key
```

The gateway Compose service has this host path as a default. Set `EGRESS_HMAC_KEY_HOST_PATH` explicitly in the server's private `.env` if the key is stored elsewhere. The gateway service itself must not be started until the key file exists with the required ownership and permissions. Do not paste the key contents into a terminal command, chat, ticket, or log. Back it up only through a separately encrypted secret-backup process.

By default only the gateway mounts this file. The worker does not receive the HMAC key in the base Compose configuration. To opt in to worker grant coordination, use the explicit `compose.runner.yaml` override (`docker compose -f compose.yaml -f compose.runner.yaml ...`); it enables `RUNNER_CONTROL_ENABLED=true` and mounts the key read-only into the trusted worker. Do not use that override until the key exists with the required ownership and permissions. The runner must never receive the key.

## Network behavior

- `egress_control` and `egress_data` are separate Docker networks marked `internal: true`.
- The worker joins `default`, `egress_control`, and `runner_control`; it does not join `egress_data`. The base Compose configuration does not mount the HMAC key into the worker. Only the explicit `compose.runner.yaml` override adds that mount and enables the feature; the runner never receives it.
- The gateway joins `default`, `egress_control`, and `egress_data`. Its listeners bind only to their explicit static private addresses, not its default-network address.
- No host port is published for either listener.
- The disabled runner joins only `runner_control` and `egress_data`; it has no default-network route.
- Direct egress denial and host/private/metadata isolation still require adversarial tests on the actual rootless runtime.

Do not enable the runner or treat this network arrangement as a verified security boundary until those tests pass. Do not switch to rootful Docker to work around a failed test.

## Worker grant integration

The worker-side integration is disabled by default. To enable the control-plane client in a future explicitly approved deployment, include `compose.runner.yaml` with the base Compose file; this override sets `RUNNER_CONTROL_ENABLED=true` and mounts the existing 32-byte egress HMAC key read-only into the worker. The worker contacts only the private egress control endpoint for HMAC-authenticated grant issuance/revocation and the private runner control endpoint for one-run execution. The grant token is held only in memory by `GrantCoordinator`, sent to Runner as a bearer header, and never written to a job payload, database row, result, or log. This wiring does not add a queue job type and does not change the existing TCP benchmark path. Since the runner executor remains disabled, this is transport groundwork only; no engine process is started.
