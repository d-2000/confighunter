# Database

The canonical domain contract is documented in [domain-model.md](domain-model.md). Ordered SQL migrations are embedded into the migration binary. The runner serializes concurrent migration processes, applies each migration transactionally, records SHA-256 checksums, rejects checksum drift, and can adopt the legacy version-1 row created by the original foundation migration.

Core entities:
- Sources and immutable source-fetch observations.
- Stable logical Config identities and immutable encrypted Config Versions.
- Source-to-config observations, including the version and snapshot observed.
- Durable Jobs with bounded retries, lease fencing, active-job deduplication, and append-only attempt/event history.

The database stores encrypted configuration envelopes only. Encryption keys are managed outside PostgreSQL. Unmeasured metrics remain NULL.
