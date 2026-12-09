# Authenticated probe foundation

This phase adds administrator-managed probe enrollment and an outbound-agent API foundation.

## Enrollment and credentials
- An administrator creates a probe through `POST /admin/probes` with a name, region, and optional provider/ASN metadata.
- The API returns a one-time `chp_` bearer token. Only its SHA-256 digest is stored in PostgreSQL; list responses never include credentials.
- `DELETE /admin/probes/{id}` disables the probe. Revocation is serialized against heartbeat, claim, and result submission; after the disable transaction commits, the credential cannot perform those operations.
- Probe tokens are independent of administrator sessions and must be provisioned to the agent through a secure out-of-band channel.

## Task producer and outbound agent

- An administrator can queue a TCP task with `POST /admin/probes/{id}/benchmark`, using a config ID and the `quick` profile.
- The server decrypts the latest stored config version, extracts a validated host/port, and keeps config/run identifiers only in the internal job payload.
- The claim response contains only the job ID, lease token, endpoint host/port, and lease duration. It never includes the raw config or internal config/run identifiers.
- `cmd/probe` is an outbound polling agent. Configure `PROBE_API_BASE_URL` and `PROBE_TOKEN_FILE`; the token file must be a regular file with permissions no broader than `0600`. HTTPS is required except for loopback development.
- Optional bounded settings: `PROBE_POLL_INTERVAL` (1s–1m), `PROBE_HTTP_TIMEOUT` (1s–1m), and `PROBE_CONNECT_TIMEOUT` (1s–5s). Defaults are 5s, 10s, and 4s respectively.
- The agent performs TCP-connect only. DNS results are checked against the public-IP policy and connections are made to pinned IP addresses. It does not execute Xray/sing-box or prove proxy usability.

## Lease recovery
- Each probe claim creates a `job_attempts` record and a `claimed` event.
- On the next claim request, expired leases assigned to that probe are recovered transactionally. If attempts remain, the job is requeued; otherwise the job and test run are marked failed and a `probe_lease_expired` TCP result is recorded.
- A result requires the current unexpired lease token. A stale or replayed result is rejected.

## Agent API
- `POST /probe/v1/heartbeat` authenticates the bearer token and updates last-seen status. Only pending/active probes can heartbeat; disabled/revoked probes cannot be reactivated.
- `GET /probe/v1/jobs/claim` requires an active probe and claims only `probe_tcp` jobs assigned to that probe, using a probe-row lock plus `FOR UPDATE SKIP LOCKED`, a two-minute lease, and a random lease token.
- `POST /probe/v1/jobs/{id}/result` requires an active probe, the probe bearer token, and the lease token. It locks the probe row before the job row, serializing result persistence with revocation. It accepts only a bounded TCP-connect result schema and persists it against the assigned run/config.
- No shell, arbitrary command, URL, process arguments, or raw config payload is accepted by these APIs.

## Deliberate limitations

- The probe agent currently performs TCP-connect measurements only. It is not a protocol benchmark and does not execute Xray/sing-box.
- An authenticated but compromised/malicious probe can submit fabricated measurements; use only controlled probes for trusted scoring.
- The API does not claim that a region label proves physical location. Operational proof of the Iran probe's network/region remains a separate deployment and verification step.
- Probe enrollment and task APIs are implemented, but production rollout still requires deployment hardening, monitoring, and operational verification.
