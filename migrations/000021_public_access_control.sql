ALTER TABLE app_settings
    ADD COLUMN public_access_enabled BOOLEAN NOT NULL DEFAULT FALSE;

GRANT SELECT, UPDATE ON TABLE app_settings TO confighunter_app;
