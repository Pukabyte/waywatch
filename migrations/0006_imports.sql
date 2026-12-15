-- Historical data import: import jobs, their staged rows and play provenance.
--
-- Growth: imports are created only by an administrator and stay until they
-- delete them. import_rows is a staging area: it is emptied when an import is
-- committed, discarded or expires (24 hours after its last change), so it
-- never holds more than the imports currently in progress.

CREATE TABLE imports (
    id               INTEGER PRIMARY KEY,
    kind             TEXT NOT NULL,              -- waywatch_json, waywatch_csv, jellystat, playback_reporting_tsv, generic_csv, server_pull
    status           TEXT NOT NULL,              -- uploaded, analyzing, ready, committing, committed, rolling_back, rolled_back, failed, cancelled, expired
    file_name        TEXT NOT NULL DEFAULT '',   -- name given by the uploader (display only)
    file_size        INTEGER NOT NULL DEFAULT 0,
    -- For server_pull: the server whose history is read. NULL once deleted.
    source_server_id INTEGER REFERENCES servers(id) ON DELETE SET NULL,
    options          TEXT NOT NULL DEFAULT '{}', -- JSON: time zone, CSV mapping, duplicate window, ...
    mapping          TEXT NOT NULL DEFAULT '{}', -- JSON: confirmed server and user mapping
    summary          TEXT NOT NULL DEFAULT '{}', -- JSON: counts and date range from analysis and commit
    errors           TEXT NOT NULL DEFAULT '[]', -- JSON: first row errors (bounded)
    error_count      INTEGER NOT NULL DEFAULT 0,
    message          TEXT NOT NULL DEFAULT '',   -- last failure or status note for the UI
    created_by       TEXT NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    committed_at     INTEGER,
    rolled_back_at   INTEGER
);
CREATE INDEX imports_status ON imports(status);

-- Normalized rows parsed from the source, waiting for preview and commit.
CREATE TABLE import_rows (
    import_id   INTEGER NOT NULL REFERENCES imports(id) ON DELETE CASCADE,
    seq         INTEGER NOT NULL,
    source_key  TEXT NOT NULL,                  -- stable key within the source (dedupe)
    server_key  TEXT NOT NULL DEFAULT '',       -- source server identity
    server_name TEXT NOT NULL DEFAULT '',
    user_key    TEXT NOT NULL DEFAULT '',       -- source user identity (id, or name when the source has no id)
    user_id     TEXT NOT NULL DEFAULT '',
    user_name   TEXT NOT NULL DEFAULT '',
    item_id     TEXT NOT NULL DEFAULT '',
    title       TEXT NOT NULL DEFAULT '',
    started_at  INTEGER NOT NULL,
    data        TEXT NOT NULL,                  -- JSON of the normalized play
    PRIMARY KEY (import_id, seq)
);
CREATE UNIQUE INDEX import_rows_key ON import_rows(import_id, source_key);
CREATE INDEX import_rows_user ON import_rows(import_id, server_key, user_key);

-- Plays created by an import point at it, so the import can be rolled back
-- as a unit. Provenance details live in plays.provenance (JSON).
ALTER TABLE plays ADD COLUMN import_id INTEGER REFERENCES imports(id) ON DELETE SET NULL;
CREATE INDEX plays_import ON plays(import_id) WHERE import_id IS NOT NULL;
