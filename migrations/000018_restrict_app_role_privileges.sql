-- Restrict the shared runtime role to the SQL operations used by the
-- server, worker and bootstrap-admin processes. Migrations run as confighunter.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'confighunter_app') THEN
        CREATE ROLE confighunter_app
            NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE
            NOINHERIT NOREPLICATION NOBYPASSRLS;
    END IF;
END
$$;

REVOKE ALL PRIVILEGES ON ALL TABLES IN SCHEMA public FROM confighunter_app;
REVOKE ALL PRIVILEGES ON ALL SEQUENCES IN SCHEMA public FROM confighunter_app;

-- Remove the broad defaults previously installed by bootstrap-app-role.sh.
ALTER DEFAULT PRIVILEGES FOR ROLE confighunter IN SCHEMA public
    REVOKE ALL PRIVILEGES ON TABLES FROM confighunter_app;
ALTER DEFAULT PRIVILEGES FOR ROLE confighunter IN SCHEMA public
    REVOKE ALL PRIVILEGES ON SEQUENCES FROM confighunter_app;

GRANT CONNECT ON DATABASE confighunter TO confighunter_app;
GRANT USAGE ON SCHEMA public TO confighunter_app;
REVOKE CREATE ON SCHEMA public FROM confighunter_app;

-- Authentication and administrator lifecycle.
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE admin_users TO confighunter_app;
GRANT SELECT, INSERT, UPDATE ON TABLE admin_recovery_codes TO confighunter_app;
GRANT SELECT, INSERT, UPDATE ON TABLE admin_sessions TO confighunter_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE admin_login_attempts TO confighunter_app;

-- Source discovery, config management and encrypted version history.
GRANT SELECT, INSERT, UPDATE ON TABLE sources TO confighunter_app;
GRANT SELECT, INSERT ON TABLE source_snapshots TO confighunter_app;
GRANT SELECT, INSERT, UPDATE ON TABLE configs TO confighunter_app;
GRANT SELECT, INSERT, UPDATE ON TABLE config_versions TO confighunter_app;
GRANT SELECT, INSERT, UPDATE ON TABLE source_config_links TO confighunter_app;

-- Jobs, probes and benchmark records. Isolated benchmark cleanup remains
-- unavailable while that execution path is feature-gated off.
GRANT SELECT, INSERT, UPDATE ON TABLE jobs TO confighunter_app;
GRANT SELECT, INSERT, UPDATE ON TABLE job_attempts TO confighunter_app;
GRANT INSERT ON TABLE job_events TO confighunter_app;
GRANT SELECT, INSERT, UPDATE ON TABLE test_runs TO confighunter_app;
GRANT SELECT, INSERT ON TABLE test_results TO confighunter_app;
GRANT SELECT, INSERT, UPDATE ON TABLE probes TO confighunter_app;

-- Scoring and Telegram ingestion.
GRANT SELECT, INSERT, UPDATE ON TABLE config_scores TO confighunter_app;
GRANT SELECT, INSERT, UPDATE ON TABLE source_scores TO confighunter_app;
GRANT SELECT, INSERT, UPDATE ON TABLE telegram_channels TO confighunter_app;
GRANT SELECT, INSERT ON TABLE telegram_updates TO confighunter_app;

-- Audit streams are append-only for the runtime role.
GRANT INSERT ON TABLE audit_logs TO confighunter_app;
GRANT INSERT ON TABLE collector_audit_events TO confighunter_app;

-- The runtime role must not access schema_migrations, publications or api_keys.
-- Sequences need USAGE for inserts that obtain generated identifiers; SELECT
-- and UPDATE (including setval) are not required by the reviewed runtime code.
GRANT USAGE ON SEQUENCE
    audit_logs_id_seq,
    collector_audit_events_id_seq,
    job_attempts_id_seq,
    job_events_id_seq,
    admin_recovery_codes_id_seq,
    admin_login_attempts_id_seq
TO confighunter_app;

-- Future tables receive no implicit DML grants. Future sequences receive only
-- USAGE so ordinary inserts using generated IDs continue to work.
ALTER DEFAULT PRIVILEGES FOR ROLE confighunter IN SCHEMA public
    GRANT USAGE ON SEQUENCES TO confighunter_app;
