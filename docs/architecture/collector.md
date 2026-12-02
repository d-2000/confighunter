# Collector safe HTTP transport

## Security boundary

The collector's HTTP client is HTTPS-only and uses a custom connection dialer. For each new TCP connection it resolves the absolute DNS name once through an injectable resolver (using a trailing dot to avoid search-domain expansion), obtains both A and AAAA answers, rejects an empty answer set, and rejects the entire set if any address violates `internal/netpolicy`. It then dials one of the exact validated IP literals; the HTTP URL hostname is not rewritten, so Go retains the original hostname for the HTTP Host header, TLS SNI, and certificate verification.

This closes the validation/use gap that occurs when code resolves a hostname for a preflight check and then lets the HTTP transport resolve it again. A later connection performs a fresh lookup and repeats the complete policy. Existing keep-alive connections remain attached to the IP that was validated when they were opened.

## Redirects and transport

- Every redirect must remain HTTPS, contain no userinfo, use port 443 (or the default), and pass hostname/literal-IP validation.
- Redirects are capped at three. The next connection is made only through the same guarded dialer, which validates all DNS answers and pins the selected IP.
- Environment proxies are disabled (`Transport.Proxy = nil`); otherwise the socket would connect to the proxy rather than the destination being checked.
- TLS 1.2 or newer, bounded dial/TLS/header/overall timeouts, bounded connection pools, a 64 KiB response-header limit, and disabled automatic compression are configured.
- `Fetch` sends only a fixed User-Agent and `Accept-Encoding: identity`, accepts no source-controlled headers or cookies, and caps response bodies at 8 MiB (2 MiB by default), and reports any Content-Encoding for a later explicitly bounded decoder.

## Test strategy

All tests use injected resolver and dialer implementations; they do not query public DNS or crawl live sources. Regression coverage includes mixed public/private A answers, unsafe AAAA alongside public A, empty/failed DNS, pinned dial address, a hostname that changes from public to private between connections (rebinding), numeric host tricks, redirect downgrade/private literal/userinfo/port restrictions, and redirect limits.

## Limitations and next gates

This is a safe transport foundation, not a complete crawler. Do not enable live discovery/fetch jobs yet. Before live fetching, add parser-specific content-type and decompression policy, per-source rate limits, concurrency budgets, structured audit events, and integration tests that exercise real TLS/SNI and redirect hops against local test servers. DNS validation is intentionally repeated in the actual dial path; redirect URL checks alone are never treated as proof that the destination IP is safe.
