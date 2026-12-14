# Public admin access control

Status: implemented in the repository; production ingress is not deployed or enabled by this change.

## Runtime design

- The application API remains published on host loopback at `127.0.0.1:8080`; SSH local forwarding continues to work.
- A separate, minimal Go ingress proxy is the only service published on public ports 80 and 443. It has no database connection and forwards HTTPS requests only to the API over a dedicated internal Docker network.
- Port 80 serves only Certbot HTTP-01 challenge files under `/.well-known/acme-challenge/`; every other path returns 404. It never proxies the admin console or API.
- The proxy starts with no HTTPS listener. The authenticated Settings control asks its private control API to open or close the TLS listener on port 443. The listener is not opened unless a currently valid, publicly trusted certificate contains the configured public IP. Compose keeps the host-to-container port-forward mapping in place; while disabled, the proxy has no TLS listener on its internal HTTPS port, so no TLS handshake or admin request reaches the application. Depending on rootless port-forward behavior, a TCP scan may still report the host port as bound. This is reverse-proxy enforcement, not a host firewall rule.
- The proxy overwrites forwarded headers and sends the actual client IP. The API trusts forwarded client addresses only from the proxy's fixed internal address, so login throttling is per client rather than shared across the proxy.
- The control API is not published to the host. It is reachable only over a dedicated internal Docker network shared by the API server and ingress proxy.
- A server heartbeat is required to keep public HTTPS enabled. If the API server stops or loses contact, the proxy closes HTTPS after at most about one minute. A server restart explicitly closes public access and resets the stored setting to off. Re-enabling remains available through the loopback API/SSH tunnel.
- TLS is limited to TLS 1.2 or newer. The certificate is reloaded on each new TLS handshake. If it is missing, untrusted, mismatched, not yet valid, expired, or has less than 24 hours remaining, enabling is rejected; an already-open listener is closed by the health watcher when certificate validation fails.
- PostgreSQL, Worker, Runner, Egress Gateway, and the proxy control API are never published publicly.

## IP certificate and renewal

Let's Encrypt IP-address certificates use the `shortlived` profile and last 160 hours. Certbot 5.4.0 supports requesting them with the webroot authenticator. The certificate must be renewed automatically; a renewal service checks every 12 hours.

1. Set `PUBLIC_ACCESS_IP` in the server's private `.env` to the VPS public IPv4 address. It must match the address users enter in the browser.
2. Start the ingress proxy and renewal service after deployment:
   `docker compose up -d ingress-proxy certbot-renew`
3. Request the initial IP certificate:
   `docker compose --profile ops run --rm certbot-issue`
4. Confirm the certificate is ready in Settings. Public access remains off until the administrator explicitly enables it.

The certificate and ACME webroot are held in named Docker volumes. The certificate private key is not stored in the repository or database. Port 80 must remain reachable from the public Internet for HTTP-01 validation and renewal; it serves only the challenge path. Port 443 has no listener while public access is disabled.

## Operator behavior and recovery

- Default state is off.
- Enabling is refused unless the proxy is reachable and the IP certificate passes trust, SAN, and validity checks.
- Disabling closes the TLS listener before the database setting is updated. If the database update fails, effective access is still closed.
- Enabling starts the TLS listener before committing the setting. If the database update or audit write fails, the API asks the proxy to close the listener again.
- Every successful administrator change is written to `audit_logs`.
- After a server restart, connect locally or with an SSH tunnel to `http://127.0.0.1:8080`, sign in with the administrator password and TOTP, then enable public access again if required.
- If the proxy or control channel is unavailable, the UI reports that the effective state cannot be confirmed; it does not report a successful change.
- If certificate renewal fails and the certificate approaches expiry, the HTTPS listener closes. The local/SSH route remains available for diagnosis.

## Security and deployment checks

Before production deployment, verify that:
- rootless Docker can publish host ports 80 and 443 on this VPS and that no other service owns them; do not switch to rootful Docker to work around a rootless port-binding issue;
- the hosting firewall permits inbound TCP 80 continuously for certificate issuance/renewal, and TCP 443 when public HTTPS access is desired;
- the VPS public IPv4 is stable and matches `PUBLIC_ACCESS_IP`;
- the initial certificate can be issued and renewal succeeds;
- the public URL uses `https://<PUBLIC_ACCESS_IP>/`, not plain HTTP;
- login, TOTP, session cookies, CSRF/origin checks, and per-client login throttling work through the proxy;
- disabling access closes the HTTPS listener, and the SSH tunnel still reaches the local panel.

This repository change does not modify the VPS, open its firewall, issue a certificate, or enable public access. Those are separate deployment actions and require explicit approval.
