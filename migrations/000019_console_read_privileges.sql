-- The admin console reads the audit log (activity page and scheduler status) and
-- the scheduler prunes retired score history. The runtime role keeps its
-- append-only guarantee for audit_logs: it may read but still cannot UPDATE or
-- DELETE audit rows. Only retired (non-current) score rows are ever deleted.
GRANT SELECT ON TABLE audit_logs TO confighunter_app;
GRANT DELETE ON TABLE config_scores TO confighunter_app;
GRANT DELETE ON TABLE source_scores TO confighunter_app;
