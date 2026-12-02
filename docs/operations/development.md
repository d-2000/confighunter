# Development workflow

1. Work on a short-lived feature branch for non-trivial changes.
2. Keep commits focused and descriptive.
3. Run `gofmt`, `go vet ./...`, and `go test ./...` before merging.
4. Add unit tests for parsing, normalization, fingerprinting, scoring, and security boundaries.
5. Add integration tests for PostgreSQL and process boundaries.
6. Do not deploy automatically from a push. Production deployment requires a separately reviewed release and explicit operator action.
7. Tag stable releases with semantic versioning.

## Local bootstrap

Copy `.env.example` to `.env`, change local-only credentials if desired, start PostgreSQL with Docker Compose, then run migrations and the API as described in the root README.
