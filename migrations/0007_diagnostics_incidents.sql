-- Streaming diagnostics, endpoint tests, incidents, maintenance windows,
-- uptime rollups and the public status page.
--
-- Every table here is pruned by a background job; the retention defaults are
-- documented in docs/diagnostics.md and docs/incidents.md.

-- ---------------------------------------------------------------- diagnostics

-- Transcoder samples collected from live session snapshots while a play is
-- transcoding. The plays table only keeps the last reported state; speed,
-- CPU and the transcoder's lead over the playback position are only known
-- while the play is live. One row per play, updated in place.
CREATE TABLE diag_play_samples (
    play_id          INTEGER PRIMARY KEY REFERENCES plays(id) ON DELETE CASCADE,
    server_id        INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    first_ts         INTEGER NOT NULL,
    last_ts          INTEGER NOT NULL,
    samples          INTEGER NOT NULL DEFAULT 0,  -- snapshots seen while transcoding
    speed_samples    INTEGER NOT NULL DEFAULT 0,  -- snapshots that carried a speed
    slow_samples     INTEGER NOT NULL DEFAULT 0,  -- speed below 1.0 while playing
    min_speed        REAL,
    sum_speed        REAL NOT NULL DEFAULT 0,
    slow_first_ts    INTEGER,
    slow_last_ts     INTEGER,
    lead_samples     INTEGER NOT NULL DEFAULT 0,  -- snapshots with a known transcoder lead
    min_lead_ms      INTEGER,                     -- transcoded position minus playback position
    max_cpu          REAL,
    hw_accel         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX diag_play_samples_last ON diag_play_samples(last_ts);

-- Administrator-defined endpoints for active network tests. Only the path
-- of the controlled test file is stored, so it always lives on the same
-- host as the endpoint.
CREATE TABLE diag_endpoints (
    id              INTEGER PRIMARY KEY,
    server_id       INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    label           TEXT NOT NULL,
    kind            TEXT NOT NULL DEFAULT 'public',   -- public, cdn, origin, proxy, other
    url             TEXT NOT NULL,
    test_path       TEXT NOT NULL DEFAULT '',         -- '' = no throughput test
    max_bytes       INTEGER NOT NULL,
    max_seconds     INTEGER NOT NULL,
    parallel        INTEGER NOT NULL,
    max_mbps        INTEGER NOT NULL,
    -- 1 only when saved by an account that may add media servers
    -- (servers.manage); allows LAN and loopback destinations.
    allow_private   INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);
CREATE INDEX diag_endpoints_server ON diag_endpoints(server_id);

CREATE TABLE diag_endpoint_results (
    id          INTEGER PRIMARY KEY,
    endpoint_id INTEGER NOT NULL REFERENCES diag_endpoints(id) ON DELETE CASCADE,
    ts          INTEGER NOT NULL,
    ok          INTEGER NOT NULL,
    result      TEXT NOT NULL            -- JSON, see internal/diagnostics/endpoint.go
);
CREATE INDEX diag_endpoint_results_endpoint ON diag_endpoint_results(endpoint_id, ts);
CREATE INDEX diag_endpoint_results_ts ON diag_endpoint_results(ts);

-- ---------------------------------------------------------------- incidents

CREATE TABLE incidents (
    id           INTEGER PRIMARY KEY,
    title        TEXT NOT NULL,
    severity     TEXT NOT NULL DEFAULT 'major',   -- minor, major, critical
    status       TEXT NOT NULL DEFAULT 'open',    -- open, resolved
    origin       TEXT NOT NULL,                   -- automatic, manual
    -- Automatic incidents: the observation source ("waywatch" for
    -- Waywatch's own polls, otherwise the reporting probe or agent) and
    -- region, if any.
    source       TEXT NOT NULL DEFAULT '',
    region       TEXT NOT NULL DEFAULT '',
    started_at   INTEGER NOT NULL,
    resolved_at  INTEGER,
    public       INTEGER NOT NULL DEFAULT 0,
    public_title TEXT NOT NULL DEFAULT '',
    reopen_count INTEGER NOT NULL DEFAULT 0,
    created_by   TEXT NOT NULL DEFAULT 'system',
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);
CREATE INDEX incidents_started ON incidents(started_at);
CREATE INDEX incidents_open ON incidents(status) WHERE status = 'open';

CREATE TABLE incident_servers (
    incident_id INTEGER NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    server_id   INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    PRIMARY KEY (incident_id, server_id)
);
CREATE INDEX incident_servers_server ON incident_servers(server_id);

-- Timeline of an incident. evidence is never shown on the public status
-- page; body is, but only for rows marked public.
CREATE TABLE incident_updates (
    id          INTEGER PRIMARY KEY,
    incident_id INTEGER NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    ts          INTEGER NOT NULL,
    kind        TEXT NOT NULL,           -- opened, note, resolved, reopened, recovered
    author      TEXT NOT NULL DEFAULT 'system',
    body        TEXT NOT NULL DEFAULT '',
    public      INTEGER NOT NULL DEFAULT 0,
    evidence    TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX incident_updates_incident ON incident_updates(incident_id, ts);

CREATE TABLE maintenance_windows (
    id          INTEGER PRIMARY KEY,
    title       TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    starts_at   INTEGER NOT NULL,
    ends_at     INTEGER NOT NULL,
    server_ids  TEXT,                    -- JSON array; NULL = every server
    public      INTEGER NOT NULL DEFAULT 0,
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE INDEX maintenance_windows_ends ON maintenance_windows(ends_at);

-- Daily availability rollup per server (UTC days), computed from
-- server_checks. Time between two checks is attributed to the earlier
-- check's result, up to a maximum gap; longer gaps count as no data.
-- Maintenance time is kept apart and excluded from uptime.
CREATE TABLE uptime_daily (
    server_id      INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    day            TEXT NOT NULL,        -- YYYY-MM-DD (UTC)
    up_ms          INTEGER NOT NULL DEFAULT 0,
    down_ms        INTEGER NOT NULL DEFAULT 0,
    maintenance_ms INTEGER NOT NULL DEFAULT 0,
    checks         INTEGER NOT NULL DEFAULT 0,
    failed         INTEGER NOT NULL DEFAULT 0,
    updated_at     INTEGER NOT NULL,
    PRIMARY KEY (server_id, day)
);

-- ---------------------------------------------------------------- permissions

-- Built-in roles: operators may view and manage incidents, viewers may view
-- them. Custom role edits are preserved (the grant is only added once).
UPDATE roles SET permissions = json_insert(permissions, '$[#]', 'incidents.view')
 WHERE builtin = 1 AND name IN ('operator', 'viewer')
   AND NOT EXISTS (SELECT 1 FROM json_each(roles.permissions) WHERE value IN ('incidents.view', '*'));
UPDATE roles SET permissions = json_insert(permissions, '$[#]', 'incidents.manage')
 WHERE builtin = 1 AND name = 'operator'
   AND NOT EXISTS (SELECT 1 FROM json_each(roles.permissions) WHERE value IN ('incidents.manage', '*'));
