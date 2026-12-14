# ConfigHunter

[فارسی](README.fa.md) · English

ConfigHunter is a personal Go application for discovering public proxy-configuration sources, collecting and normalizing candidate configurations, testing selected candidates, ranking the results, and letting the owner copy a chosen configuration into their own client. It is not a traffic relay or a proxy server.

> **Project status:** Active development. The repository contains source discovery and collection, configuration parsing and encrypted storage, administrator authentication, Persian admin console foundations, TCP-only benchmarking, regional scoring, authenticated probe APIs and agent workflows, and a fail-closed runner broker contract. Production deployment and real Xray/sing-box execution inside a security-certified isolated runtime are not complete.

## Goals

- Discover and track public configuration sources.
- Parse, normalize, deduplicate, and version supported proxy configurations.
- Measure connectivity safely and distinguish TCP reachability from real proxy-protocol performance.
- Score configurations and sources using explainable, region-aware evidence.
- Provide a simple, private administrator workflow for reviewing, testing, ranking, and copying configurations.

## Architecture

- Go modular monolith with independently runnable server, worker, probe, and operations processes.
- PostgreSQL for persistence and durable job lifecycle.
- Docker Compose for development and deployment packaging; production deployment is a separate, explicitly approved activity.
- Untrusted source content and configuration payloads are treated as data, never executable instructions.
- Secrets are supplied at runtime and must never be committed.

## Current capabilities

- Guarded source collection, GitHub/Web discovery, and Telegram Bot API ingestion for explicitly allowlisted channels.
- URI and Base64 parsing plus initial Xray and sing-box outbound parsing.
- Encrypted configuration payload storage, versioning, fingerprints, and duplicate-aware import flows.
- Administrator authentication with password and TOTP/recovery-code support.
- Persian embedded admin-console foundations for source, config, Telegram, and job workflows.
- Bounded TCP-connect benchmark profiles and region-scoped, explainable scoring.
- Authenticated probe enrollment, heartbeat, job leasing, TCP task execution, and result submission.
- Typed trusted-runner broker lifecycle contract with fail-closed cleanup behavior.
- Optional scheduler (off by default) that collects from active sources and maintains scores/history; it never queues benchmark jobs (see [docs/scheduler.md](docs/scheduler.md)).
- Source scores reflect config quality, originality and supply freshness, not just whether the URL is reachable; oversized feeds are truncated at the per-source limit instead of rejected.

See [the personal v1 scope](docs/product-scope-personal-v1.md) for the agreed product boundary and [the roadmap](docs/roadmap.md) for implementation status.

## Important limitations

- TCP-connect measurements do **not** establish successful proxy-protocol handshakes or throughput.
- Xray/sing-box process execution in a per-run isolated sandbox is not enabled. The runtime mechanism and adversarial isolation evidence are still pending.
- A probe's configured region label does not by itself prove its physical or network location.
- Public repository visibility does not grant a license to reuse the code. No open-source license has been granted unless and until a license file is added.

## Local development

Requirements: Go 1.27.4+ and Docker Compose v2.

1. Copy `.env.example` to `.env` and review every value.
2. Start PostgreSQL: `docker compose up -d postgres`.
3. Run migrations: `go run ./cmd/migrate`.
4. Start the API: `go run ./cmd/server`.
5. Check health: `curl http://127.0.0.1:8080/health`.

The API listens on loopback by default. Set `HTTP_ADDR=0.0.0.0:8080` only when intentionally exposing it behind an appropriately configured network boundary.

## Security

Never commit production credentials, API keys, probe tokens, private keys, keyrings, real configuration payloads, or populated environment files. Report suspected vulnerabilities privately to the repository owner rather than publishing exploit details in an issue.

## Repository layout

- `cmd/server`: HTTP API process.
- `cmd/worker`: background source collection and job worker.
- `cmd/probe`: regional probe agent.
- `cmd/migrate`: database migration runner.
- `internal`: application packages.
- `migrations`: versioned SQL migrations.
- `deployments/docker`: container build assets.
- `docs`: architecture, security, API, database, and operations notes.

## License

No license file is currently provided. All rights are reserved; public visibility alone does not grant permission to copy, modify, redistribute, or use this software. A license decision will be made separately.
