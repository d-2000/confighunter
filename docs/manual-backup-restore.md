# Manual Backup and Restore (Internal Alpha)

This workflow creates a manually initiated encrypted recovery bundle containing a PostgreSQL custom-format dump, the exact external encryption keyring used by the application, SHA-256 checksums, and a recovery note.

The archive is encrypted with age using a passphrase entered interactively. The passphrase is never accepted as a command-line argument or environment variable. Store it separately from the bundle. If it is lost, the backup cannot be recovered.

## Requirements

- Docker Compose v2 and access to the running ConfigHunter Compose project.
- age, jq, tar, and sha256sum on the operator host.
- A configured CONFIG_ENCRYPTION_KEYS_HOST_PATH in the Compose environment.
- A private backup destination outside the repository checkout.

## Create a backup

From the repository checkout, as the deployment account:

\`\`\`bash
chmod +x ops/backup.sh ops/restore.sh
./ops/backup.sh
\`\`\`

The default destination is $HOME/.local/state/confighunter/backups. Override it with an absolute BACKUP_DIR outside the repository. The directory must be owned by the current user with mode 0700. The resulting .tar.gz.age file is mode 0600.

The script checks PostgreSQL health, creates and lists the dump, validates and copies the matching keyring, generates checksums, and only then encrypts and atomically publishes the bundle. Temporary plaintext files are stored in a mode-0700 directory and removed on exit. Store the passphrase separately.

## Restore into an isolated database

1. Create a new, empty PostgreSQL database on the intended recovery instance. Do not use the production database name.
2. Choose a new keyring destination that does not already exist.
3. Run:

\`\`\`bash
./ops/restore.sh /absolute/path/confighunter-YYYYMMDDTHHMMSSZ.tar.gz.age confighunter_restore /absolute/path/to/recovered-keyring.json
\`\`\`

The restore script refuses the configured production database, requires an existing empty target database, rejects unexpected archive entries, verifies all SHA-256 checksums, validates the keyring structure, and validates the PostgreSQL archive before restoring. It never uses pg_restore --clean and never overwrites an existing keyring destination.

After restore, the script runs the verify-backup container against the restored database and recovered keyring. It decrypts every config_versions payload using its recorded key ID and verifies the SHA-256 hash against version_hash. A successful pg_restore alone is not considered a successful recovery.

## Operational constraints

- This is a manual workflow; there is no scheduler, retention policy, or automatic notification.
- The bundle and its passphrase must be stored separately.
- A matching keyring is essential. Do not rotate or discard keys needed by historical versions.
- Restore is intentionally limited to a separate empty database. Application cutover, DNS changes, and production replacement are separate, explicitly approved operations.
- The workflow does not claim to validate host or Docker runtime security.
