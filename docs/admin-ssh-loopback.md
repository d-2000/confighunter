# Admin panel over an SSH local tunnel

The admin panel can be used over an SSH local forward without enabling public
HTTP access. Keep the server port published on the host loopback address:

```yaml
ports:
  - "127.0.0.1:8080:8080"
```

For rootless Docker port forwarding, the server may see the Docker bridge
gateway as the TCP peer instead of `127.0.0.1`. The production admin
middleware therefore accepts plain HTTP only when all of the following hold:

- The `Origin` is same-origin and uses a loopback IP literal such as
  `http://127.0.0.1:18080`.
- The request peer is a loopback address or an explicitly trusted single-host
  address from `ADMIN_HTTP_TRUSTED_PEERS`.
- The request passes the existing CSRF token and Fetch Metadata checks.

`ADMIN_HTTP_TRUSTED_PEERS` is a comma-separated list of single-address CIDRs
(`/32` for IPv4 or `/128` for IPv6). Broad ranges are rejected. The Compose
default is `172.18.0.1/32`, matching the default bridge gateway used by the
current deployment. Override it in the server's environment if the Docker
network gateway differs. An empty value disables the Docker-peer exception.

This setting does not trust `X-Forwarded-For`, `X-Forwarded-Host`, or any
other forwarded header. HTTPS requests retain the existing production
behavior. Do not publish the server port on `0.0.0.0` or a public interface
for this workflow.
