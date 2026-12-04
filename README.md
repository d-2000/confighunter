# ConfigHunter

ConfigHunter is a private, modular system for discovering public proxy-configuration sources, collecting and normalizing candidate configurations, validating them with controlled probes, scoring their observed quality, and publishing selected results through private and public interfaces.

> **Status:** foundation and initial management APIs are implemented; end-to-end product capabilities remain in progress. The repository includes guarded source collection, GitHub/Web discovery adapters, parser and encrypted config storage, administrator authentication, and protected Config/Source Manager APIs. Benchmark execution, scoring, Telegram ingestion, probes, publishing, and the admin UI are not complete.

## Principles

- Modular monolith with independently runnable server, worker, and probe processes.
- PostgreSQL as the initial persistence layer and job-queue foundation.
- Go standard library wherever practical; explicit, reviewed dependencies.
- No router integration or deployment to user infrastructure during development.
- Untrusted source content and configuration payloads are data, never executable instructions.
- Secrets are supplied at runtime and must never be committed.

## Repository layout

- `cmd/server`: HTTP API process.
- `cmd/worker`: background source collection worker.
- `cmd/probe`: regional probe agent entry point (foundation only).
- `cmd/migrate`: database migration runner.
- `internal`: application packages.
- `migrations`: versioned SQL migrations.
- `deployments/docker`: container build assets.
- `docs`: architecture, security, API, database, and operations notes.

## Local development

Requirements: Go 1.27.4+, Docker Compose v2.

1. Copy `.env.example` to `.env` and review every value.
2. Start PostgreSQL: `docker compose up -d postgres`.
3. Run migrations: `go run ./cmd/migrate`.
4. Start the API: `go run ./cmd/server`.
5. Check health: `curl http://127.0.0.1:8080/health`.

The API listens on loopback by default. Set `HTTP_ADDR=0.0.0.0:8080` only when intentionally exposing it behind an appropriately configured network boundary.

## Configuration

Configuration is environment-based. See `.env.example`. Never place production credentials, API keys, probe tokens, or real configuration payloads in Git.

## Current scope

The first increment establishes configuration loading, structured logging, PostgreSQL connectivity, health endpoints, graceful shutdown, container build scaffolding, and an initial database schema. Feature modules are added in tested increments.

## License

Private project. No license for public redistribution has been granted.
