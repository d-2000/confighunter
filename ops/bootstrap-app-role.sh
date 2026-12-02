#!/usr/bin/env bash
set -Eeuo pipefail

# Creates/updates the restricted runtime role. The Postgres admin password is
# consumed only inside the database container; APP_DB_PASSWORD is never echoed.
docker compose exec -T postgres sh -ec 'psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v app_password="$APP_DB_PASSWORD"' <<'SQL'
SELECT format(
  CASE
    WHEN EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'confighunter_app')
      THEN 'ALTER ROLE confighunter_app WITH LOGIN PASSWORD %L NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS'
    ELSE 'CREATE ROLE confighunter_app WITH LOGIN PASSWORD %L NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS'
  END,
  :'app_password'
) \gexec

REVOKE confighunter FROM confighunter_app;
GRANT CONNECT ON DATABASE confighunter TO confighunter_app;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
REVOKE CREATE ON SCHEMA public FROM confighunter_app;
GRANT USAGE ON SCHEMA public TO confighunter_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO confighunter_app;
GRANT USAGE, SELECT, UPDATE ON ALL SEQUENCES IN SCHEMA public TO confighunter_app;

ALTER DEFAULT PRIVILEGES FOR ROLE confighunter IN SCHEMA public
  GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO confighunter_app;
ALTER DEFAULT PRIVILEGES FOR ROLE confighunter IN SCHEMA public
  GRANT USAGE, SELECT, UPDATE ON SEQUENCES TO confighunter_app;
SQL

echo "Restricted database role confighunter_app is ready."
