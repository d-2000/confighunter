# Public admin access control

Status: implemented in the repository; production ingress is not deployed or enabled by this change.

## Runtime design

- The application API remains published on host loopback at `127.0.0.1:8080`; SSH local forwarding continues to work.
- A separate, minimal Go ingress proxy is the only service published on the configurable public HTTPS port. Its default host port is `18443`, leaving TCP `443` available for the NX proxy. The container listens internally on `8443`.
- The ingress proxy has no database connection and forwards HTTPS requests only to the API over a dedicated internal Docker network.
- The proxy starts with no HTTPS listener. The authenticated Settings control asks its private control API to open or close the TLS listener. The listener is not opened unless a currently valid, publicly trusted certificate contains the configured DNS hostname.
- The API trusts forwarded client addresses only from the proxy's fixed internal address, so login throttling is per client rather than shared across the proxy.
- The control API is not published to the host. It is reachable only over a dedicated internal Docker network shared by the API server and ingress proxy.
- A server heartbeat is required to keep public HTTPS enabled. If the API server stops or loses contact, the proxy closes HTTPS after at most about one minute. A server restart explicitly closes public access and resets the stored setting to off.
- TLS is limited to TLS 1.2 or newer. The certificate is reloaded on each new TLS handshake. If it is missing, untrusted, mismatched, not yet valid, expired, or has less than 24 hours remaining, enabling is rejected; an already-open listener is closed by the health watcher when certificate validation fails.
- PostgreSQL, Worker, Runner, Egress Gateway, and the proxy control API are never published publicly.

## Domain certificate and host configuration

The operator obtains and renews the certificate out of band (for example, using an ACME DNS-01 challenge). ConfigHunter does not run Certbot and does not require public port 80 for certificate issuance.

1. Set `PUBLIC_ACCESS_HOST` to the exact DNS name used in the browser, for example `config.softland.top`.
2. Set `TLS_HOST_DIR` to a host directory containing `fullchain.pem` and `privkey.pem`. The directory is mounted read-only into the ingress proxy at `/run/tls`.
3. Set `PUBLIC_ACCESS_CERT_PATH` and `PUBLIC_ACCESS_KEY_PATH` to the corresponding host paths. These paths are displayed in Settings for operator guidance; the proxy itself reads the fixed container paths `/run/tls/fullchain.pem` and `/run/tls/privkey.pem`.
4. Set `PUBLIC_ACCESS_HTTPS_PORT=18443` (or another free high port). Host TCP `443` remains reserved for NX/Xray inbound. The application API remains on loopback `127.0.0.1:8080`.
5. Validate the Compose configuration, then recreate the ingress proxy during a controlled maintenance step. Do not give the application Docker socket or host-management privileges to apply port changes.
6. Confirm the certificate is ready in Settings. Public access remains off until the administrator explicitly enables it.

The certificate private key is not stored in the repository or database. It is mounted read-only only into the isolated ingress proxy. Port `80` is not published by ConfigHunter. Public management URL format is `https://<PUBLIC_ACCESS_HOST>:<PUBLIC_ACCESS_HTTPS_PORT>/`.

## Operator behavior and recovery

- Default state is off.
- Enabling is refused unless the proxy is reachable and the domain certificate passes trust, SAN, and validity checks.
- Disabling closes the TLS listener before the database setting is updated. If the database update fails, effective access is still closed.
- Enabling starts the TLS listener before committing the setting. If the database update or audit write fails, the API asks the proxy to close the listener again.
- Every successful administrator change is written to `audit_logs`.
- After a server restart, connect locally or with an SSH tunnel to `http://127.0.0.1:8080`, sign in with the administrator password and TOTP, then enable public access again if required.
- If the proxy or control channel is unavailable, the UI reports that the effective state cannot be confirmed; it does not report a successful change.
- If certificate renewal fails and the certificate approaches expiry, the HTTPS listener closes. The local/SSH route remains available for diagnosis.

## Security and deployment checks

Before production deployment, verify that:
- DNS for the configured hostname resolves to the VPS public address;
- the hosting firewall permits inbound TCP `18443` (or the configured HTTPS port), while TCP `443` remains assigned to NX;
- the certificate chain is publicly trusted, contains the configured hostname in its SAN, and has more than 24 hours remaining;
- `TLS_HOST_DIR` contains readable certificate files and is mounted read-only;
- `docker compose config --quiet` succeeds after editing `.env`;
- login, TOTP, session cookies, CSRF/origin checks, and per-client login throttling work through the proxy;
- disabling access closes the HTTPS listener, and the SSH tunnel still reaches the local panel.

This repository change does not modify the VPS, open its firewall, install NX, issue a certificate, or enable public access. Those are separate deployment actions and require explicit approval.
