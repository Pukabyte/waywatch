-- Endpoint groups and comparisons: several test endpoints of one media
-- server (for example a CDN hostname, the direct origin and an internal
-- reverse proxy) tested one after another with the same bounded suite, so
-- their results can be compared side by side and over time. See
-- docs/cdn.md.

CREATE TABLE diag_endpoint_groups (
    id               INTEGER PRIMARY KEY,
    server_id        INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    -- Remote probe checks (internal/infra) whose latest per-location
    -- results are shown next to the comparison. JSON array of check ids;
    -- only checks linked to the same server are accepted.
    probe_check_ids  TEXT NOT NULL DEFAULT '[]',
    -- Scheduled comparisons: 0 = off (the default), otherwise the interval
    -- in minutes (30 to 1440).
    schedule_minutes INTEGER NOT NULL DEFAULT 0,
    next_run_at      INTEGER,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);
CREATE INDEX diag_endpoint_groups_server ON diag_endpoint_groups(server_id);
CREATE INDEX diag_endpoint_groups_due ON diag_endpoint_groups(next_run_at) WHERE schedule_minutes > 0;

-- Members are endpoints of the group's server, tested in position order.
CREATE TABLE diag_endpoint_group_members (
    group_id    INTEGER NOT NULL REFERENCES diag_endpoint_groups(id) ON DELETE CASCADE,
    endpoint_id INTEGER NOT NULL REFERENCES diag_endpoints(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    PRIMARY KEY (group_id, endpoint_id)
) WITHOUT ROWID;
CREATE INDEX diag_endpoint_group_members_endpoint ON diag_endpoint_group_members(endpoint_id);

-- One comparison run. result is the full JSON (see
-- internal/diagnostics/compare.go), including a snapshot of the endpoint
-- labels so the run stays readable after endpoints change.
CREATE TABLE diag_comparisons (
    id          INTEGER PRIMARY KEY,
    group_id    INTEGER NOT NULL REFERENCES diag_endpoint_groups(id) ON DELETE CASCADE,
    ts          INTEGER NOT NULL,
    source      TEXT NOT NULL,           -- manual, scheduled
    duration_ms INTEGER NOT NULL,
    result      TEXT NOT NULL
);
CREATE INDEX diag_comparisons_group ON diag_comparisons(group_id, ts);
CREATE INDEX diag_comparisons_ts ON diag_comparisons(ts);

-- The numbers of each endpoint in a comparison, for trend charts and the
-- degradation trigger. NULL = not measured in that run (never zero).
CREATE TABLE diag_comparison_points (
    comparison_id   INTEGER NOT NULL REFERENCES diag_comparisons(id) ON DELETE CASCADE,
    endpoint_id     INTEGER NOT NULL REFERENCES diag_endpoints(id) ON DELETE CASCADE,
    ts              INTEGER NOT NULL,
    ok              INTEGER NOT NULL,
    dns_ms          REAL,
    connect_ms      REAL,
    tls_ms          REAL,
    ttfb_ms         REAL,
    range_ms        REAL,
    single_mbps     REAL,
    parallel_mbps   REAL,
    capped          INTEGER NOT NULL DEFAULT 0,  -- a transfer reached the bandwidth limit
    requests        INTEGER NOT NULL DEFAULT 0,
    failed_requests INTEGER NOT NULL DEFAULT 0,
    cache_first     TEXT NOT NULL DEFAULT '',    -- cache class of the first and the repeat request
    cache_second    TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (comparison_id, endpoint_id)
) WITHOUT ROWID;
CREATE INDEX diag_comparison_points_endpoint ON diag_comparison_points(endpoint_id, ts);
