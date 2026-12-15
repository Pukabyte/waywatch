-- Infrastructure monitoring agents and remote probes.
-- Agents push to Waywatch; only SHA-256 hashes of enrollment tokens and agent
-- credentials are stored.

CREATE TABLE infra_agents (
    id                INTEGER PRIMARY KEY,
    name              TEXT NOT NULL,
    location          TEXT NOT NULL DEFAULT '',        -- administrator-set label, e.g. "Europe" or "Home"
    roles             TEXT NOT NULL DEFAULT '[]',      -- JSON array: metrics, probe
    interval_seconds  INTEGER NOT NULL DEFAULT 30,
    credential_hash   TEXT UNIQUE,                     -- NULL once revoked
    credential_prefix TEXT NOT NULL DEFAULT '',
    revoked_at        INTEGER,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL,
    last_seen_at      INTEGER,
    last_sample_at    INTEGER,
    last_ip           TEXT NOT NULL DEFAULT '',
    version           TEXT NOT NULL DEFAULT '',
    hostname          TEXT NOT NULL DEFAULT '',
    os                TEXT NOT NULL DEFAULT '',
    arch              TEXT NOT NULL DEFAULT '',
    agent_roles       TEXT NOT NULL DEFAULT '[]',      -- roles the agent reports it runs
    capabilities      TEXT NOT NULL DEFAULT '[]'       -- JSON array of capability reports
);

CREATE TABLE infra_enrollments (
    id          INTEGER PRIMARY KEY,
    token_hash  TEXT NOT NULL UNIQUE,
    prefix      TEXT NOT NULL,
    name        TEXT NOT NULL DEFAULT '',
    location    TEXT NOT NULL DEFAULT '',
    roles       TEXT NOT NULL DEFAULT '[]',
    created_by  INTEGER REFERENCES accounts(id) ON DELETE SET NULL,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL,
    used_at     INTEGER,
    agent_id    INTEGER REFERENCES infra_agents(id) ON DELETE SET NULL
);

-- Metric samples. res is the bucket width in seconds: 0 = raw sample,
-- 300 = 5-minute rollup, 3600 = hourly rollup. Raw rows have n = 1.
CREATE TABLE infra_metrics (
    agent_id INTEGER NOT NULL REFERENCES infra_agents(id) ON DELETE CASCADE,
    res      INTEGER NOT NULL,
    metric   TEXT NOT NULL,
    label    TEXT NOT NULL DEFAULT '',
    ts       INTEGER NOT NULL,
    avg      REAL NOT NULL,
    min      REAL NOT NULL,
    max      REAL NOT NULL,
    n        INTEGER NOT NULL,
    PRIMARY KEY (agent_id, res, metric, label, ts)
) WITHOUT ROWID;
CREATE INDEX infra_metrics_latest ON infra_metrics(agent_id, res, ts);
CREATE INDEX infra_metrics_age ON infra_metrics(res, ts);

CREATE TABLE infra_probe_checks (
    id               INTEGER PRIMARY KEY,
    name             TEXT NOT NULL,
    kind             TEXT NOT NULL,                    -- http, dns, tcp, latency, tls, http_range, throughput
    target           TEXT NOT NULL,
    server_id        INTEGER REFERENCES servers(id) ON DELETE SET NULL,
    interval_seconds INTEGER NOT NULL,
    timeout_ms       INTEGER NOT NULL,
    config           TEXT NOT NULL DEFAULT '{}',
    agent_ids        TEXT,                             -- JSON array; NULL = every probe agent
    enabled          INTEGER NOT NULL DEFAULT 1,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);

CREATE TABLE infra_probe_results (
    id         INTEGER PRIMARY KEY,
    check_id   INTEGER NOT NULL REFERENCES infra_probe_checks(id) ON DELETE CASCADE,
    agent_id   INTEGER NOT NULL REFERENCES infra_agents(id) ON DELETE CASCADE,
    ts         INTEGER NOT NULL,
    ok         INTEGER NOT NULL,
    latency_ms REAL,
    error      TEXT NOT NULL DEFAULT '',
    detail     TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX infra_probe_results_check ON infra_probe_results(check_id, agent_id, ts);
CREATE INDEX infra_probe_results_ts ON infra_probe_results(ts);
CREATE INDEX infra_probe_results_agent ON infra_probe_results(agent_id);
