-- Waywatch initial schema.
-- Conventions:
--   * All timestamps are INTEGER Unix milliseconds, UTC.
--   * Media-server derived rows always carry server_id so that records from
--     different servers (and providers) never merge implicitly.
--   * Booleans are INTEGER 0/1.

CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,           -- JSON
    updated_at INTEGER NOT NULL
);

-- ---------------------------------------------------------------- auth

CREATE TABLE roles (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    builtin     INTEGER NOT NULL DEFAULT 0,
    permissions TEXT NOT NULL DEFAULT '[]'   -- JSON array of permission strings
);

CREATE TABLE accounts (
    id               INTEGER PRIMARY KEY,
    username         TEXT NOT NULL UNIQUE COLLATE NOCASE,
    password_hash    TEXT NOT NULL,
    role_id          INTEGER NOT NULL REFERENCES roles(id),
    -- Optional restriction to a set of server ids (JSON array). NULL = all servers.
    server_scope     TEXT,
    totp_secret_enc  BLOB,
    totp_enabled     INTEGER NOT NULL DEFAULT 0,
    disabled         INTEGER NOT NULL DEFAULT 0,
    failed_logins    INTEGER NOT NULL DEFAULT 0,
    locked_until     INTEGER,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    last_login_at    INTEGER
);

CREATE TABLE auth_sessions (
    id           TEXT PRIMARY KEY,            -- SHA-256 of the cookie token, hex
    account_id   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    csrf_token   TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    ip           TEXT NOT NULL DEFAULT '',
    user_agent   TEXT NOT NULL DEFAULT '',
    -- 0 until the second factor has been verified for accounts with TOTP.
    mfa_passed   INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX auth_sessions_account ON auth_sessions(account_id);
CREATE INDEX auth_sessions_expires ON auth_sessions(expires_at);

CREATE TABLE api_tokens (
    id           INTEGER PRIMARY KEY,
    account_id   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    prefix       TEXT NOT NULL,               -- first characters, shown in UI
    token_hash   TEXT NOT NULL UNIQUE,        -- SHA-256 hex
    scopes       TEXT NOT NULL DEFAULT '[]',  -- JSON array of permissions (subset of the account's)
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER,
    last_used_at INTEGER
);

CREATE TABLE audit_log (
    id          INTEGER PRIMARY KEY,
    ts          INTEGER NOT NULL,
    account_id  INTEGER,
    actor       TEXT NOT NULL,                -- username or "system"
    action      TEXT NOT NULL,                -- e.g. server.create, session.terminate
    target      TEXT NOT NULL DEFAULT '',
    details     TEXT NOT NULL DEFAULT '{}',   -- JSON, never secrets
    ip          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX audit_log_ts ON audit_log(ts);

-- ---------------------------------------------------------------- servers

CREATE TABLE servers (
    id               INTEGER PRIMARY KEY,
    name             TEXT NOT NULL,
    provider         TEXT NOT NULL CHECK (provider IN ('emby','jellyfin','silo')),
    url              TEXT NOT NULL,
    credential_enc   BLOB NOT NULL,           -- AES-GCM encrypted JSON credential
    tls_skip_verify  INTEGER NOT NULL DEFAULT 0,
    ca_cert_pem      TEXT NOT NULL DEFAULT '',
    enabled          INTEGER NOT NULL DEFAULT 1,
    remote_id        TEXT NOT NULL DEFAULT '',  -- server's own identifier
    remote_name      TEXT NOT NULL DEFAULT '',
    version          TEXT NOT NULL DEFAULT '',
    capabilities     TEXT NOT NULL DEFAULT '{}',-- JSON capability map from last detection
    status           TEXT NOT NULL DEFAULT 'unknown', -- online, offline, degraded, unknown
    status_message   TEXT NOT NULL DEFAULT '',
    last_seen_at     INTEGER,
    status_changed_at INTEGER,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);

CREATE TABLE server_checks (
    id         INTEGER PRIMARY KEY,
    server_id  INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    ts         INTEGER NOT NULL,
    ok         INTEGER NOT NULL,
    latency_ms INTEGER,
    error      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX server_checks_server_ts ON server_checks(server_id, ts);

-- ---------------------------------------------------------------- media-server entities

-- A person across servers. Created only by explicit administrator linking.
CREATE TABLE people (
    id           INTEGER PRIMARY KEY,
    display_name TEXT NOT NULL,
    notes        TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL
);

CREATE TABLE media_users (
    id               INTEGER PRIMARY KEY,
    server_id        INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    remote_id        TEXT NOT NULL,
    name             TEXT NOT NULL,
    is_admin         INTEGER NOT NULL DEFAULT 0,
    is_disabled      INTEGER NOT NULL DEFAULT 0,
    person_id        INTEGER REFERENCES people(id) ON DELETE SET NULL,
    first_seen_at    INTEGER NOT NULL,
    last_seen_at     INTEGER NOT NULL,
    last_activity_at INTEGER,
    UNIQUE (server_id, remote_id)
);
CREATE INDEX media_users_person ON media_users(person_id);

CREATE TABLE labels (
    id    INTEGER PRIMARY KEY,
    name  TEXT NOT NULL UNIQUE,
    color TEXT NOT NULL DEFAULT ''
);
CREATE TABLE media_user_labels (
    media_user_id INTEGER NOT NULL REFERENCES media_users(id) ON DELETE CASCADE,
    label_id      INTEGER NOT NULL REFERENCES labels(id) ON DELETE CASCADE,
    PRIMARY KEY (media_user_id, label_id)
);

CREATE TABLE devices (
    id            INTEGER PRIMARY KEY,
    server_id     INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    remote_id     TEXT NOT NULL,
    name          TEXT NOT NULL DEFAULT '',
    client        TEXT NOT NULL DEFAULT '',
    app_version   TEXT NOT NULL DEFAULT '',
    last_user_id  INTEGER REFERENCES media_users(id) ON DELETE SET NULL,
    first_seen_at INTEGER NOT NULL,
    last_seen_at  INTEGER NOT NULL,
    UNIQUE (server_id, remote_id)
);

CREATE TABLE libraries (
    id          INTEGER PRIMARY KEY,
    server_id   INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    remote_id   TEXT NOT NULL,
    name        TEXT NOT NULL,
    kind        TEXT NOT NULL DEFAULT '',   -- movies, tvshows, music, books, mixed, other
    item_count  INTEGER,                    -- NULL when unknown
    updated_at  INTEGER NOT NULL,
    UNIQUE (server_id, remote_id)
);

-- Daily snapshot of library size for growth charts.
CREATE TABLE library_snapshots (
    library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
    day        TEXT NOT NULL,               -- YYYY-MM-DD (UTC)
    item_count INTEGER NOT NULL,
    PRIMARY KEY (library_id, day)
);

-- ---------------------------------------------------------------- playback history

CREATE TABLE plays (
    id                 INTEGER PRIMARY KEY,
    server_id          INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    remote_session_id  TEXT NOT NULL DEFAULT '',
    media_user_id      INTEGER REFERENCES media_users(id) ON DELETE SET NULL,
    device_id          INTEGER REFERENCES devices(id) ON DELETE SET NULL,
    user_name          TEXT NOT NULL DEFAULT '',  -- denormalized at play time
    item_remote_id     TEXT NOT NULL DEFAULT '',
    item_type          TEXT NOT NULL DEFAULT '',  -- movie, episode, track, audiobook, video, livetv, other
    title              TEXT NOT NULL DEFAULT '',
    series_title       TEXT NOT NULL DEFAULT '',
    season_number      INTEGER,
    episode_number     INTEGER,
    year               INTEGER,
    library_remote_id  TEXT NOT NULL DEFAULT '',
    client             TEXT NOT NULL DEFAULT '',
    device_name        TEXT NOT NULL DEFAULT '',
    app_version        TEXT NOT NULL DEFAULT '',
    ip_address         TEXT NOT NULL DEFAULT '',
    is_remote          INTEGER,                   -- NULL = unknown

    started_at         INTEGER NOT NULL,
    stopped_at         INTEGER,
    last_seen_at       INTEGER NOT NULL,
    media_duration_ms  INTEGER,                   -- NULL = unknown
    start_position_ms  INTEGER NOT NULL DEFAULT 0,
    last_position_ms   INTEGER NOT NULL DEFAULT 0,
    max_position_ms    INTEGER NOT NULL DEFAULT 0,
    watched_ms         INTEGER NOT NULL DEFAULT 0, -- excludes paused time and seeks
    paused_ms          INTEGER NOT NULL DEFAULT 0,
    pause_count        INTEGER NOT NULL DEFAULT 0,
    seek_count         INTEGER NOT NULL DEFAULT 0,

    play_method        TEXT NOT NULL DEFAULT 'unknown', -- direct_play, direct_stream, transcode, unknown
    video_decision     TEXT NOT NULL DEFAULT '',  -- direct, copy, transcode, ''
    audio_decision     TEXT NOT NULL DEFAULT '',
    transcode_reasons  TEXT NOT NULL DEFAULT '[]',
    hw_accel           TEXT NOT NULL DEFAULT '',
    container          TEXT NOT NULL DEFAULT '',
    source_video_codec TEXT NOT NULL DEFAULT '',
    source_audio_codec TEXT NOT NULL DEFAULT '',
    source_width       INTEGER,
    source_height      INTEGER,
    source_bitrate     INTEGER,
    source_hdr         TEXT NOT NULL DEFAULT '',
    stream_video_codec TEXT NOT NULL DEFAULT '',
    stream_audio_codec TEXT NOT NULL DEFAULT '',
    stream_width       INTEGER,
    stream_height      INTEGER,
    stream_bitrate     INTEGER,
    subtitle_codec     TEXT NOT NULL DEFAULT '',
    subtitle_burn_in   INTEGER,
    -- Estimated from bitrate x watched time; never measured unless bandwidth_measured = 1.
    est_bytes          INTEGER,
    bandwidth_measured INTEGER NOT NULL DEFAULT 0,

    state              TEXT NOT NULL DEFAULT 'playing', -- playing, paused, ended
    outcome            TEXT,     -- completed, abandoned, interrupted, estimated (NULL while active)
    end_reason         TEXT NOT NULL DEFAULT '',  -- stopped, disappeared, server_offline, app_restart, imported
    completion_pct     REAL,
    source             TEXT NOT NULL DEFAULT 'live', -- live, import:tautulli, import:jellystat, ...
    provenance         TEXT NOT NULL DEFAULT '{}',
    import_key         TEXT,                       -- dedupe key for imported rows
    UNIQUE (server_id, import_key)
);
CREATE INDEX plays_started ON plays(started_at);
CREATE INDEX plays_server_started ON plays(server_id, started_at);
CREATE INDEX plays_user_started ON plays(media_user_id, started_at);
CREATE INDEX plays_item ON plays(server_id, item_remote_id);
CREATE INDEX plays_active ON plays(state) WHERE state <> 'ended';

CREATE TABLE play_events (
    id          INTEGER PRIMARY KEY,
    play_id     INTEGER NOT NULL REFERENCES plays(id) ON DELETE CASCADE,
    ts          INTEGER NOT NULL,
    kind        TEXT NOT NULL,  -- start, pause, resume, seek, stop, method_change, stale, error, buffer_suspected
    position_ms INTEGER,
    details     TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX play_events_play ON play_events(play_id, ts);
CREATE INDEX play_events_ts ON play_events(ts);

-- ---------------------------------------------------------------- defaults

INSERT INTO roles (name, description, builtin, permissions) VALUES
 ('admin',    'Full access to everything',                         1, '["*"]'),
 ('operator', 'Monitor, run diagnostics and manage streams',       1,
   '["activity.view","history.view","users.view","users.view_ip","libraries.view","stats.view","servers.view","diagnostics.run","streams.terminate","streams.message","notifications.view"]'),
 ('viewer',   'Read-only access without sensitive IP information', 1,
   '["activity.view","history.view","users.view","libraries.view","stats.view","servers.view"]');
