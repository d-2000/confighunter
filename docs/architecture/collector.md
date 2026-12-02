# Collector safe HTTP transport

## Security boundary

The collector's HTTP client is HTTPS-only and uses a custom connection dialer. For each new TCP connection it resolves the absolute DNS name once through an injectable resolver (using a trailing dot to avoid search-domain expansion), obtains both A and AAAA answers, rejects an empty answer set, and rejects the entire set if any address violates `internal/netpolicy`. It then dials one of the exact validated IP literals; the HTTP URL hostname is not rewritten, so Go retains the original hostname for the HTTP Host header, TLS SNI, and certificate verification.

This closes the validation/use gap that occurs when code resolves a hostname for a preflight check and then lets the HTTP transport resolve it again. A later connection performs a fresh lookup and repeats the complete policy. Existing keep-alive connections remain attached to the IP that was validated when they were opened.

## Redirects and transport

- Every redirect must remain HTTPS, contain no userinfo, use port 443 (or the default), and pass hostname/literal-IP validation.
- Redirects are capped at three. The next connection is made only through the same guarded dialer, which validates all DNS answers and pins the selected IP.
- Environment proxies are disabled (`Transport.Proxy = nil`); otherwise the socket would connect to the proxy rather than the destination being checked.
- TLS 1.2 or newer, bounded dial/TLS/header/overall timeouts, bounded connection pools, a 64 KiB response-header limit, and disabled automatic compression are configured.
- `Fetch` sends only a fixed User-Agent and `Accept-Encoding: gzip, identity;q=0.1`; source-controlled headers and cookies are never forwarded.
- Content-Type is mandatory and allowlisted. Content-Encoding accepts only identity or gzip. Compressed and decoded bytes are bounded and gzip expansion is capped.
- DNS validation is repeated in the actual dial path; redirect URL checks alone are never treated as proof that the destination IP is safe.

## Limits and audit behavior

The Fetcher enforces a per-source in-process concurrency limit and minimum request-start interval. The default is two in-flight requests and one second between starts. This is not a distributed quota: multiple worker processes each have their own limiter. Source cardinality is capped to bound memory, but limiter state is process-local.

Audit events contain only source ID, event type, hostname, timestamp, and a stable error code. They never contain full URLs, query strings, credentials, or response bodies. The default logger emits structured JSON to stdout. `PostgresAuditLogger` is available for durable redacted event storage; callers must explicitly inject it into `NewFetcherWithPolicy`. Database persistence failures are returned to the caller (fail closed for the fetch operation).

## Current implementation boundary

This package is a safe HTTP transport, not yet a complete source-to-config pipeline. A production worker must resolve targets by registered Source ID, persist source snapshots, parse and validate bounded content, canonicalize and fingerprint configs, encrypt version payloads, and record job attempts/events. Raw response bodies must not be stored in snapshots or job payloads. The worker remains disabled until those stages and their integration tests are implemented.
