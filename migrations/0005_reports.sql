-- Scheduled reports: definitions, delivery channels and run history.

CREATE TABLE reports (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL,
    enabled     INTEGER NOT NULL DEFAULT 1,  -- schedule active; disabled reports can still be previewed, sent and downloaded
    sections    TEXT NOT NULL DEFAULT '[]',  -- JSON array of section ids, in display order
    server_ids  TEXT,                        -- JSON array; NULL = every server
    schedule    TEXT NOT NULL DEFAULT '{}',  -- JSON {frequency,time,weekday,day_of_month,timezone}
    range_kind  TEXT NOT NULL,               -- previous_day, previous_week, previous_month
    top_n       INTEGER NOT NULL DEFAULT 10,
    branding    TEXT NOT NULL DEFAULT '{}',  -- JSON {title,footer,show_logo}
    next_run_at INTEGER,                     -- next scheduled run (UTC ms); NULL when the schedule is off
    last_run_at INTEGER,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

-- Notification channels a report is delivered to.
CREATE TABLE report_channels (
    report_id  INTEGER NOT NULL REFERENCES reports(id) ON DELETE CASCADE,
    channel_id INTEGER NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
    PRIMARY KEY (report_id, channel_id)
);
CREATE INDEX report_channels_channel ON report_channels(channel_id);

-- One row per run (scheduled or manual). Bounded: at most 100 rows per
-- report and nothing older than 180 days (pruned after each run and hourly).
CREATE TABLE report_runs (
    id          INTEGER PRIMARY KEY,
    report_id   INTEGER NOT NULL REFERENCES reports(id) ON DELETE CASCADE,
    trigger     TEXT NOT NULL,                -- schedule, manual
    status      TEXT NOT NULL,                -- running, sent, partial, failed, skipped
    scheduled_at INTEGER,                     -- the scheduled time for schedule runs
    started_at  INTEGER NOT NULL,
    finished_at INTEGER,
    duration_ms INTEGER,
    range_from  INTEGER NOT NULL,
    range_to    INTEGER NOT NULL,
    timezone    TEXT NOT NULL DEFAULT 'UTC',
    error       TEXT NOT NULL DEFAULT '',
    deliveries  TEXT NOT NULL DEFAULT '[]',   -- JSON [{channel_id,channel_name,channel_kind,ok,status,attempts,error}]; never secrets
    actor       TEXT NOT NULL DEFAULT ''      -- account name for manual runs
);
CREATE INDEX report_runs_report ON report_runs(report_id, id);
CREATE INDEX report_runs_started ON report_runs(started_at);

-- Built-in read-only roles may view reports; only administrators manage them.
UPDATE roles SET permissions = json_insert(permissions, '$[#]', 'reports.view')
 WHERE builtin = 1 AND name IN ('operator', 'viewer')
   AND NOT EXISTS (SELECT 1 FROM json_each(roles.permissions) WHERE value IN ('reports.view', '*'));
