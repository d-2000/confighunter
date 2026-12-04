# Authenticated probe foundation

This phase adds administrator-managed probe enrollment and an outbound-agent API foundation.

## Enrollment and credentials
- An administrator creates a probe through `POST /admin/probes` with a name, region, and optional provider/ASN metadata.
- The API returns a one-time `chp_` bearer token. Only its SHA-256 digest is stored in PostgreSQL; list responses never include credentials.
- `DELETE /admin/probes/{id}` disables the probe. Disabled credentials cannot heartbeat, claim work, or submit results.
- Probe tokens are independent of administrator sessions and must be provisioned to the agent through a secure out-of-band channel.

## Agent API
- `POST /probe/v1/heartbeat` authenticates the bearer token and updates last-seen status.
- `GET /probe/v1/jobs/claim` claims only `probe_tcp` jobs assigned to that probe, using `FOR UPDATE SKIP LOCKED`, a two-minute lease, and a random lease token.
- `POST /probe/v1/jobs/{id}/result` requires both the probe bearer token and the lease token. It accepts only a bounded TCP-connect result schema and persists it against the assigned run/config.
- No shell, arbitrary command, URL, process arguments, or raw config payload is accepted by these APIs.

## Deliberate limitations
- This is the authenticated control/API foundation, not a deployable probe agent release.
- The existing `cmd/probe` entrypoint remains fail-closed until its outbound HTTP client, polling lifecycle, bounded TCP executor, credential-file handling, and shutdown behavior are implemented.
- No production jobs are dispatched to probes yet. The next step is a typed admin task producer that decrypts and validates the selected config server-side and creates the minimal endpoint task; the agent must independently enforce public-IP policy and pin DNS results.
- The API does not claim that a region label proves physical location. Operational proof of the Iran probe's network/region remains a separate deployment and verification step.
