# Benchmark MVP — safe TCP reachability

This phase adds an administrator-triggered quick benchmark that measures only TCP connection establishment to the public endpoint encoded in a stored config.

## What it measures
- Resolve the endpoint hostname once.
- Reject the destination if any returned address is not globally routable according to the existing conservative netpolicy policy.
- Pin the TCP connection to the selected resolved IP to avoid a second DNS lookup/rebinding between validation and connect.
- Record connect latency in milliseconds, or a coarse error code: dns_failed, destination_rejected, tcp_timeout, tcp_connect_failed, endpoint_invalid.
- Store the run and result in test_runs / test_results; region is external and engine is tcp-connect-v1. The actual started_at timestamp is set when the worker begins the measurement.

## Explicit limitations
- No Xray or sing-box process is launched.
- No proxy handshake, HTTP-through-proxy, download/upload, jitter, reliability sampling, or speed test is performed.
- The worker never interprets arbitrary config fields as process arguments.
- The benchmark does not change config status to verified and does not publish connection links.
- Only quick is accepted. Standard and deep remain unavailable until the isolated runner and bounded test profiles are implemented.
- This is a control-plane VPS measurement, not an Iran probe result. iran-vps and authenticated remote probes remain separate work.

## API
- POST /admin/configs/{id}/benchmark with {"profile":"quick"} queues a deduplicated job.
- GET /admin/configs/{id}/benchmarks returns up to 20 metadata-only results.
- Both routes require the existing administrator session and CSRF/origin controls.
- The job payload contains only config/run UUIDs. The encrypted config remains in config_versions.

The single existing worker consumes benchmark_tcp jobs alongside source collection. Benchmark jobs use the same baseline priority as collection jobs so a sustained test backlog does not starve Discovery. The queue is durable and leased; no additional process or container is introduced.

The admin console exposes a Quick TCP action per config and a metadata-only result table. Runs remain visible while queued or running, and permanent validation/decryption failures retain a coarse error code. No connection payload or secret is returned.
