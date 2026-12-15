-- External integrations (Sonarr, Radarr, download clients, request managers,
-- ...) and the Prometheus metrics endpoint settings.

-- One row per configured integration. The latest check result is kept on the
-- row itself (overwritten on every check), so storage does not grow with
-- time. The number of integrations is capped by the application.
CREATE TABLE integrations (
    id                    INTEGER PRIMARY KEY,
    kind                  TEXT NOT NULL,              -- sonarr, radarr, sabnzbd, ...
    name                  TEXT NOT NULL,
    url                   TEXT NOT NULL,
    enabled               INTEGER NOT NULL DEFAULT 1,
    config                TEXT NOT NULL DEFAULT '{}', -- JSON, non-secret settings only
    secret_enc            BLOB,                       -- AES-GCM encrypted JSON of secret settings (API keys, passwords)
    tls_skip_verify       INTEGER NOT NULL DEFAULT 0,
    ca_cert_pem           TEXT NOT NULL DEFAULT '',
    poll_interval_seconds INTEGER NOT NULL DEFAULT 60,
    -- Latest check result.
    status                TEXT NOT NULL DEFAULT 'unknown', -- ok, warning, error, unknown
    status_message        TEXT NOT NULL DEFAULT '',
    version               TEXT NOT NULL DEFAULT '',
    result                TEXT NOT NULL DEFAULT '{}', -- JSON {stats, issues}; bounded by the application
    last_checked_at       INTEGER,
    last_success_at       INTEGER,
    last_duration_ms      INTEGER,
    status_changed_at     INTEGER,
    created_at            INTEGER NOT NULL,
    updated_at            INTEGER NOT NULL
);

-- Prometheus endpoint: disabled until an administrator enables it.
INSERT OR IGNORE INTO settings (key, value, updated_at)
VALUES ('metrics', '{"enabled":false,"allow_unauthenticated":false}', CAST(strftime('%s','now') AS INTEGER) * 1000);

-- Built-in roles: operators and viewers may see integration status;
-- operators may also scrape metrics. Administrators hold "*".
UPDATE roles SET permissions = json_insert(permissions, '$[#]', 'integrations.view')
 WHERE builtin = 1 AND name IN ('operator', 'viewer')
   AND NOT EXISTS (SELECT 1 FROM json_each(roles.permissions) WHERE value = 'integrations.view');
UPDATE roles SET permissions = json_insert(permissions, '$[#]', 'metrics.view')
 WHERE builtin = 1 AND name = 'operator'
   AND NOT EXISTS (SELECT 1 FROM json_each(roles.permissions) WHERE value = 'metrics.view');
