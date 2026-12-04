# Egress gateway runtime

## Purpose and current boundary

The `egress-gateway` Compose service hosts two distinct HTTP listeners in one process:

- Control: `172.30.0.2:8091`, reachable by the worker through the internal `egress_control` network. It accepts only HMAC-authenticated `POST /v1/grants`.
- Data: `172.31.0.2:8092`, reachable only by services attached to the internal `egress_data` network. It accepts only bearer-protected HTTP CONNECT requests.

The gateway also joins Compose's default network to dial the one pinned public IP/port authorized by each grant. It publishes no host ports. The worker is attached to the control network, not the data network. A future runner must be attached only to the data network and must not join the default, database, or control networks.

The Compose topology now includes a fail-closed runner service. It joins only the dedicated internal `runner_control` network and the internal `egress_data` network; it has no default-network, database, or egress-control attachment, no host-published port, no keyring, and no HMAC key. The worker is not yet attached to `runner_control`, and its runner client is not yet wired to benchmark jobs. The runner uses `DisabledExecutor`, so readiness remains unavailable and every execution request returns 503.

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

The Compose file has this host path as a default, so existing Compose commands remain usable before the gateway is enabled. Set `EGRESS_HMAC_KEY_HOST_PATH` explicitly in the server's private `.env` if the key is stored elsewhere. The gateway service itself must not be started until the key file exists with the required ownership and permissions. Do not paste the key contents into a terminal command, chat, ticket, or log. Back it up only through a separately encrypted secret-backup process.

At this stage only the gateway mounts this file. When worker grant delivery is implemented, the trusted worker will receive the same key through a read-only mount. The runner must never receive it.

## Network behavior

- `egress_control` and `egress_data` are separate Docker networks marked `internal: true`.
- The worker joins `default` and `egress_control`; it does not join `egress_data` or `runner_control` yet.
- The gateway joins `default`, `egress_control`, and `egress_data`. Its listeners bind only to their explicit static private addresses, not its default-network address.
- No host port is published for either listener.
- The disabled runner joins only `runner_control` and `egress_data`; it has no default-network route. The worker will join `runner_control` only in a later integration change.
- Direct egress denial and host/private/metadata isolation still require adversarial tests on the actual rootless runtime.

Do not enable the runner or treat this network arrangement as a verified security boundary until those tests pass. Do not switch to rootful Docker to work around a failed test.
