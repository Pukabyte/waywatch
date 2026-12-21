-- Incremental library passes read only the items a server added or changed
-- since the last pass, so the complete pass can run rarely and is kept for
-- removals. An incremental pass never changes the pass generation. Its
-- position is saved per page like a complete pass. Additive only.
ALTER TABLE library_sync ADD COLUMN last_incremental_at INTEGER;  -- start of the last finished incremental (or complete) pass
ALTER TABLE library_sync ADD COLUMN incr_running INTEGER NOT NULL DEFAULT 0;
ALTER TABLE library_sync ADD COLUMN incr_started_at INTEGER;
ALTER TABLE library_sync ADD COLUMN incr_since INTEGER;           -- changed-since time of the running pass
ALTER TABLE library_sync ADD COLUMN incr_failed_at INTEGER;

CREATE TABLE library_sync_incremental (
    server_id         INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    library_remote_id TEXT NOT NULL,
    name              TEXT NOT NULL DEFAULT '',
    position          INTEGER NOT NULL DEFAULT 0,
    cursor            TEXT NOT NULL DEFAULT '',
    done              INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (server_id, library_remote_id)
);
