CREATE TABLE telegram_channels (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 source_id UUID NOT NULL UNIQUE REFERENCES sources(id) ON DELETE RESTRICT,
 chat_id BIGINT NOT NULL UNIQUE,
 username TEXT NOT NULL UNIQUE CHECK (username ~ '^[A-Za-z0-9_]{5,32}$'),
 title TEXT NOT NULL DEFAULT '',
 enabled BOOLEAN NOT NULL DEFAULT TRUE,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE telegram_updates (
 update_id BIGINT PRIMARY KEY CHECK (update_id >= 0),
 chat_id BIGINT NOT NULL,
 message_id BIGINT NOT NULL CHECK (message_id > 0),
 imported_configs INTEGER NOT NULL DEFAULT 0 CHECK (imported_configs >= 0),
 processed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX telegram_channels_enabled_idx ON telegram_channels(chat_id) WHERE enabled;
