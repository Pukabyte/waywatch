-- Notifications: channels, rules, delivery log and in-app notifications.

-- Set after the first successful inventory sync of a server. "New user" and
-- "new device" notifications are only raised once a baseline exists, so
-- adding a server does not announce every account it already has.
ALTER TABLE servers ADD COLUMN inventory_baseline_at INTEGER;

CREATE TABLE notification_channels (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL,
    kind        TEXT NOT NULL,              -- discord, slack, teams, telegram, email, gotify, ntfy, webhook, inapp
    enabled     INTEGER NOT NULL DEFAULT 1,
    config      TEXT NOT NULL DEFAULT '{}', -- JSON, non-secret settings only
    secret_enc  BLOB,                       -- AES-GCM encrypted JSON of secret settings (URLs, tokens, passwords)
    quiet_hours TEXT NOT NULL DEFAULT '{}', -- JSON {enabled,start,end,timezone}
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE TABLE notification_rules (
    id                 INTEGER PRIMARY KEY,
    name               TEXT NOT NULL,
    trigger            TEXT NOT NULL,
    enabled            INTEGER NOT NULL DEFAULT 1,
    server_ids         TEXT,                       -- JSON array; NULL = every server
    conditions         TEXT NOT NULL DEFAULT '{}', -- JSON filters and thresholds
    template           TEXT NOT NULL DEFAULT '{}', -- JSON custom templates; empty = defaults
    cooldown_seconds   INTEGER NOT NULL DEFAULT 0,
    bypass_quiet_hours INTEGER NOT NULL DEFAULT 0,
    escalation_minutes INTEGER NOT NULL DEFAULT 0, -- server_offline only; 0 = no escalation
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL
);

-- Channels a rule sends to. escalation = 1 marks escalation targets.
CREATE TABLE notification_rule_channels (
    rule_id    INTEGER NOT NULL REFERENCES notification_rules(id) ON DELETE CASCADE,
    channel_id INTEGER NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
    escalation INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (rule_id, channel_id, escalation)
);
CREATE INDEX notification_rule_channels_channel ON notification_rule_channels(channel_id);

-- Every notification decision: sent, failed, suppressed or dropped. Pruned
-- by age and count. Never contains secrets.
CREATE TABLE notification_deliveries (
    id           INTEGER PRIMARY KEY,
    ts           INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    rule_id      INTEGER REFERENCES notification_rules(id) ON DELETE SET NULL,
    channel_id   INTEGER REFERENCES notification_channels(id) ON DELETE SET NULL,
    channel_name TEXT NOT NULL DEFAULT '',
    channel_kind TEXT NOT NULL DEFAULT '',
    trigger      TEXT NOT NULL,
    server_id    INTEGER,                         -- no FK: the log outlives deleted servers
    dedup_key    TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL,                   -- queued, retrying, sent, failed, suppressed, dropped
    reason       TEXT NOT NULL DEFAULT '',        -- quiet_hours, cooldown, duplicate, queue_full, shutdown, channel_disabled
    attempts     INTEGER NOT NULL DEFAULT 0,
    last_error   TEXT NOT NULL DEFAULT '',
    title        TEXT NOT NULL DEFAULT '',
    escalation   INTEGER NOT NULL DEFAULT 0,
    test         INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX notification_deliveries_ts ON notification_deliveries(ts);

-- In-application notifications, shared by every account that may see the
-- server; read state is per account.
CREATE TABLE notifications_inapp (
    id         INTEGER PRIMARY KEY,
    ts         INTEGER NOT NULL,
    rule_id    INTEGER REFERENCES notification_rules(id) ON DELETE SET NULL,
    channel_id INTEGER REFERENCES notification_channels(id) ON DELETE SET NULL,
    trigger    TEXT NOT NULL,
    server_id  INTEGER,                    -- NULL = not tied to a server (test messages)
    severity   TEXT NOT NULL DEFAULT 'info',
    title      TEXT NOT NULL,
    body       TEXT NOT NULL DEFAULT '',
    test       INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX notifications_inapp_ts ON notifications_inapp(ts);

CREATE TABLE notification_reads (
    notification_id INTEGER NOT NULL REFERENCES notifications_inapp(id) ON DELETE CASCADE,
    account_id      INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    read_at         INTEGER NOT NULL,
    PRIMARY KEY (notification_id, account_id)
);
