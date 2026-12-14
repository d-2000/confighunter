CREATE TABLE app_settings (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    telegram_daily_report_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    telegram_daily_report_time TIME NOT NULL DEFAULT TIME '09:00',
    telegram_daily_report_timezone TEXT NOT NULL DEFAULT 'Asia/Tehran',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO app_settings (singleton) VALUES (TRUE)
ON CONFLICT (singleton) DO NOTHING;

CREATE TABLE telegram_daily_reports (
    report_date DATE PRIMARY KEY,
    status TEXT NOT NULL CHECK (status IN ('sending', 'sent', 'failed')),
    new_configs INTEGER NOT NULL DEFAULT 0 CHECK (new_configs >= 0),
    sources_checked INTEGER NOT NULL DEFAULT 0 CHECK (sources_checked >= 0),
    attempted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    sent_at TIMESTAMPTZ,
    error_code TEXT NOT NULL DEFAULT ''
);

GRANT SELECT, UPDATE ON TABLE app_settings TO confighunter_app;
GRANT SELECT, INSERT, UPDATE ON TABLE telegram_daily_reports TO confighunter_app;
