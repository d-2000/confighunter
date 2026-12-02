# Collector and processing pipeline

## Safe transport boundary

The production pipeline accepts only the concrete `collector.Fetcher` in its constructor. The Fetcher is HTTPS-only and uses a custom connection dialer. For each new TCP connection it resolves the absolute DNS name once through an injectable resolver (using a trailing dot to avoid search-domain expansion), obtains both A and AAAA answers, rejects an empty answer set, and rejects the entire set if any address violates `internal/netpolicy`. It then dials one of the exact validated IP literals; the HTTP URL hostname is not rewritten, so Go retains the original hostname for the HTTP Host header, TLS SNI, and certificate verification.

Every redirect is checked again, must remain HTTPS on port 443, and is capped at three hops. The next socket is always opened through the guarded dialer, which repeats DNS validation and pins the selected IP. Environment proxies are disabled. The transport applies TLS 1.2+, bounded dial/TLS/header/overall timeouts, bounded connection pools, a 64 KiB response-header limit, and disabled automatic compression. Content-Type is mandatory and allowlisted; only identity/gzip content encodings are accepted and compressed plus decoded bodies are bounded.

## Per-source controls and audit

Fetcher enforces per-source in-process concurrency and request-start interval limits (default two in flight and one second between starts). This is intentionally a process-local limiter, not a distributed quota. The source registry bounds tracked source cardinality. Audit events contain only source ID, event type, hostname, timestamp and stable error code; they never contain full URLs, query strings, credentials or response bodies. The worker injects a PostgreSQL-backed audit logger and treats audit persistence failures as fetch failures.

## Source-to-config lifecycle

Only a `collect_source` job with a JSON `source_id` is accepted. Its URL is read from the registered `sources.canonical_url` row; a URL supplied in a job payload is ignored because no such field is defined. The source must be pending or active. The production processor constructor requires the guarded Collector Fetcher, preventing accidental substitution with an unguarded HTTP client in production wiring.

Fetched bytes remain in memory, are bounded, and are parsed as newline-delimited URI configs. The initial parser accepts authority-style URI forms for VLESS, VMess, Trojan, Shadowsocks, Hysteria2/Hy2, TUIC, SOCKS and HTTP when an explicit host and valid port are present. Encoded/opaque feed variants (notably the common base64-JSON VMess form and opaque Shadowsocks links) are not decoded by this first parser and are ignored; those require protocol-specific parsers before claiming full subscription compatibility. It canonicalizes the scheme and DNS host case, removes presentation fragments, deduplicates by SHA-256, rejects oversized lines and caps a feed at 1,000 configs. This is a conservative URI-level validator, not a protocol handshake or reachability test. Unsupported or malformed lines are ignored; a feed with no valid supported config is recorded as rejected.

Each config fingerprint and version hash is SHA-256 over the canonical URI bytes. The exact canonical bytes, including credentials, are encrypted with AES-256-GCM using a random nonce. The config UUID is authenticated as associated data. The worker requires an out-of-band 32-byte key supplied as base64 through `CONFIG_ENCRYPTION_KEY_B64` and a non-empty `CONFIG_ENCRYPTION_KEY_ID`; it refuses to start without them. The database stores ciphertext and key ID, never the plaintext payload. Key rotation requires retaining old keys for decryption and introducing the new key ID for new writes.

A single transaction stores the metadata-only source snapshot, upserts config identities and encrypted versions, links source/config/version/snapshot, and updates source lifecycle timestamps. No raw response body is stored. Job claiming uses `FOR UPDATE SKIP LOCKED`, unique lease tokens, bounded attempts, backoff, attempt rows and job events. Completion is fenced by worker ID, lease token and unexpired lease; stale workers cannot mark a reclaimed job complete.

## Operational notes

The worker requires migrations 1–3 to be applied and the encryption key environment variables configured. The in-process limiter does not coordinate across multiple worker replicas. The worker lease is two minutes; the current bounded fetch operation has a 20-second HTTP timeout, leaving margin for parse and persistence. Job retries use exponential backoff capped at five minutes. Do not deploy until the migration and PostgreSQL integration suite pass in CI and an operator has provisioned and backed up the encryption key.
