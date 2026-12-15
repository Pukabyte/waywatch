-- Automated rules: administrator-defined condition -> action policies.
-- Enforcement (messages to viewers, stopping streams) is off by default at
-- every level: globally (settings key 'rules.enforcement'), per rule
-- (enforce = 0) and new rules start in dry-run mode (dry_run = 1).

CREATE TABLE rules (
    id                 INTEGER PRIMARY KEY,
    name               TEXT NOT NULL,
    description        TEXT NOT NULL DEFAULT '',
    enabled            INTEGER NOT NULL DEFAULT 1,
    condition          TEXT NOT NULL,              -- condition kind from the rules registry
    params             TEXT NOT NULL DEFAULT '{}', -- JSON thresholds, validated against the condition's parameters
    filters            TEXT NOT NULL DEFAULT '{}', -- JSON {server_ids, users, clients, devices, libraries, item_types}
    exceptions         TEXT NOT NULL DEFAULT '{}', -- JSON {users, devices, clients, ip_ranges}
    actions            TEXT NOT NULL DEFAULT '[]', -- JSON list of {kind, ...}
    hold_seconds       INTEGER NOT NULL DEFAULT 0,
    cooldown_seconds   INTEGER NOT NULL DEFAULT 900,
    dry_run            INTEGER NOT NULL DEFAULT 1,
    -- Explicit per-rule opt-in for viewer-facing actions. The account that
    -- opted in must keep streams.message / streams.terminate for the actions
    -- to run; it is re-checked every time.
    enforce            INTEGER NOT NULL DEFAULT 0,
    enforce_account_id INTEGER REFERENCES accounts(id) ON DELETE SET NULL,
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL
);

-- What each rule matched and what happened (or would have happened in
-- dry-run mode). Pruned by age and count. Never contains IP addresses or
-- secrets.
CREATE TABLE rule_events (
    id          INTEGER PRIMARY KEY,
    ts          INTEGER NOT NULL,
    rule_id     INTEGER REFERENCES rules(id) ON DELETE SET NULL,
    rule_name   TEXT NOT NULL,
    condition   TEXT NOT NULL,
    server_id   INTEGER,                    -- no FK: the log outlives deleted servers
    subject_key TEXT NOT NULL,
    subject     TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL,              -- triggered, dry_run, cooldown
    summary     TEXT NOT NULL DEFAULT '',
    details     TEXT NOT NULL DEFAULT '{}', -- JSON {value, threshold, unit, sessions}
    actions     TEXT NOT NULL DEFAULT '[]'  -- JSON list of {kind, status, reason, target}
);
CREATE INDEX rule_events_ts ON rule_events(ts);
CREATE INDEX rule_events_rule ON rule_events(rule_id, ts);

-- Operators monitor and manage streams; let them see the rules too.
UPDATE roles SET permissions = json_insert(permissions, '$[#]', 'rules.view')
 WHERE name = 'operator' AND builtin = 1
   AND NOT EXISTS (SELECT 1 FROM json_each(roles.permissions) WHERE value = 'rules.view');
