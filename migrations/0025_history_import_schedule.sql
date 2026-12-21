-- Automatic Playback Reporting imports. Each enabled schedule rereads the
-- source, so rows deferred while an item is still playing are never skipped.
CREATE TABLE history_import_schedules (
    server_id        INTEGER PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
    enabled          INTEGER NOT NULL DEFAULT 0,
    interval_seconds INTEGER NOT NULL DEFAULT 900 CHECK(interval_seconds BETWEEN 300 AND 86400),
    time_zone        TEXT NOT NULL DEFAULT 'UTC',
    last_started_at  INTEGER,
    last_success_at  INTEGER,
    last_error       TEXT NOT NULL DEFAULT '',
    updated_at       INTEGER NOT NULL
);
