# Architecture overview

ConfigHunter starts as a modular monolith with separately runnable processes, not a fleet of microservices.

## Processes

- **Server:** HTTP API, administration, health/readiness, source and candidate query endpoints.
- **Worker:** scheduled discovery, collection, parsing, validation, scoring, and publication jobs.
- **Probe:** regional execution agent. It initiates outbound TLS connections to the control plane and accepts only typed, bounded jobs.
- **Migration runner:** applies reviewed, versioned database migrations.

## Data flow

Discovery -> source registry -> collector -> parser/normalizer -> fingerprint/deduplication -> staged tests -> regional results -> scores/confidence -> publication.

## Initial deployment topology

One central VPS outside Iran hosts the API, PostgreSQL, dashboard, scheduler, and initial foreign worker. A small independent Iran VPS is planned as a separate probe. Probe enrollment and deployment are future milestones; no router is a probe target or dependency.

## Design constraints

- PostgreSQL is the initial source of truth and job queue.
- Keep provider-specific discovery adapters isolated.
- Store canonical fingerprints separately from version hashes.
- Missing measurements remain NULL, never fabricated zeroes.
- Region-specific observations remain distinguishable.
- Public output is a curated projection, not a database dump.
