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
- Content-Type is mandatory and allowlisted: `text/plain`, `text/html`, `text/csv`, YAML, JSON, and GitHub JSON. Unknown, missing, binary, XML, and executable/script media types are rejected.
- Content-Encoding accepts only identity or gzip. Compressed wire bytes and decoded bytes are each capped by the configured limit (8 MiB absolute maximum; 2 MiB default), and gzip expansion is additionally capped at 20:1. Brotli, deflate, and stacked encodings are rejected. Automatic transport decompression remains disabled.

## Test strategy

Unit tests use injected resolver and dialer implementations; they do not query public DNS or crawl live sources. An integration test uses a locally generated, test-trusted certificate and local HTTPS server while the test dialer maps the validated public dial target to the local listener. It verifies the original SNI and HTTP Host across a real TLS handshake and HTTPS redirect hop. Coverage also includes mixed public/private A answers, unsafe AAAA alongside public A, empty/failed DNS, pinned dial address, DNS rebinding between connections, redirect downgrade/private literal/userinfo/port restrictions, and redirect limits.

## Limitations and next gates

This is a safe transport foundation, not a complete crawler. Do not enable live discovery/fetch jobs yet. Per-source request controls are now enforced in the Fetcher: the default is at most two in-flight requests per source and at least one second between request starts; both are configurable. Source IDs are bounded and tracked-source cardinality is capped. Structured JSON audit events are emitted to stdout by default and record fetch start/success/failure, security rejection, rate limiting, and concurrency limiting with only source ID, event type, host, timestamp, and a stable error code—never full URLs, query strings, credentials, or response bodies. Callers can inject an alternate audit sink. Before live fetching, durable production audit-log persistence and an operational review of source quotas remain required. DNS validation is intentionally repeated in the actual dial path; redirect URL checks alone are never treated as proof that the destination IP is safe.
