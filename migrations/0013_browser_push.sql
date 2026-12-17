-- Browser push notifications (Web Push, RFC 8030 / 8291 / 8292).
--
-- One row per browser that turned on notifications for a Waywatch account.
-- The push endpoint and the browser's keys are stored encrypted: the
-- endpoint is a capability URL and the keys allow encrypting messages to
-- the browser. The application server (VAPID) key pair is kept in the
-- settings table under 'notify.push.vapid', its private key encrypted.
CREATE TABLE push_subscriptions (
    id              INTEGER PRIMARY KEY,
    account_id      INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    endpoint_hash   TEXT NOT NULL UNIQUE,       -- hex SHA-256 of the endpoint URL
    push_host       TEXT NOT NULL,              -- host name of the browser vendor's push service
    secret_enc      BLOB NOT NULL,              -- AES-GCM encrypted JSON {endpoint, p256dh, auth}
    label           TEXT NOT NULL DEFAULT '',   -- for example "Firefox on Linux"
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    last_success_at INTEGER,
    last_error_at   INTEGER,
    last_error      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX push_subscriptions_account ON push_subscriptions(account_id);
