-- Per-item library tracking (internal/library, docs/library.md).
--
-- library_items holds one row per item a media server lists (movies,
-- episodes, tracks, audiobooks, videos, and the series episodes belong to).
-- Rows are matched to plays on (server_id, remote_id) =
-- (plays.server_id, plays.item_remote_id). Every metadata column is NULL or
-- '' when the server did not report it.
CREATE TABLE library_items (
    id                INTEGER PRIMARY KEY,
    server_id         INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    remote_id         TEXT NOT NULL,
    library_remote_id TEXT NOT NULL DEFAULT '',
    item_type         TEXT NOT NULL,                -- movie, episode, track, audiobook, video, other, series
    title             TEXT NOT NULL DEFAULT '',
    parent_remote_id  TEXT NOT NULL DEFAULT '',     -- series of an episode, album of a track
    parent_title      TEXT NOT NULL DEFAULT '',
    season_number     INTEGER,
    episode_number    INTEGER,
    year              INTEGER,
    added_at          INTEGER,                      -- the server's own "added" time
    runtime_ms        INTEGER,
    container         TEXT NOT NULL DEFAULT '',
    video_codec       TEXT NOT NULL DEFAULT '',
    width             INTEGER,
    height            INTEGER,
    resolution        TEXT NOT NULL DEFAULT '',     -- 4K, 1080p, 720p, 576p, 480p, SD (derived); '' = unknown or no video
    hdr               TEXT NOT NULL DEFAULT '',
    audio_codecs      TEXT NOT NULL DEFAULT '',     -- comma-separated, distinct
    bitrate           INTEGER,                      -- bits per second
    size_bytes        INTEGER,                      -- NULL = not reported
    imdb_id           TEXT NOT NULL DEFAULT '',
    tmdb_id           TEXT NOT NULL DEFAULT '',
    tvdb_id           TEXT NOT NULL DEFAULT '',
    meta_hash         TEXT NOT NULL DEFAULT '',     -- skips rewriting unchanged rows
    first_seen_at     INTEGER NOT NULL,             -- when Waywatch first listed it
    last_seen_at      INTEGER NOT NULL,
    removed_at        INTEGER,                      -- NULL while present
    seen_gen          INTEGER NOT NULL DEFAULT 0,   -- sync pass that last listed it
    missing_syncs     INTEGER NOT NULL DEFAULT 0,   -- complete passes in a row that did not list it
    UNIQUE (server_id, remote_id)
);
CREATE INDEX library_items_present ON library_items(server_id, item_type) WHERE removed_at IS NULL;
CREATE INDEX library_items_added ON library_items(added_at) WHERE removed_at IS NULL;
CREATE INDEX library_items_removed ON library_items(removed_at) WHERE removed_at IS NOT NULL;
CREATE INDEX library_items_parent ON library_items(server_id, parent_remote_id);
CREATE INDEX library_items_imdb ON library_items(imdb_id) WHERE imdb_id <> '';
CREATE INDEX library_items_tmdb ON library_items(tmdb_id) WHERE tmdb_id <> '';
CREATE INDEX library_items_tvdb ON library_items(tvdb_id) WHERE tvdb_id <> '';

-- Genres and cast of an item, as reported (cast capped per item).
CREATE TABLE library_item_tags (
    item_id INTEGER NOT NULL REFERENCES library_items(id) ON DELETE CASCADE,
    kind    TEXT NOT NULL,     -- genre, actor
    name    TEXT NOT NULL,
    PRIMARY KEY (item_id, kind, name)
) WITHOUT ROWID;
CREATE INDEX library_item_tags_name ON library_item_tags(kind, name);

-- Additions and removals detected after a server's first complete sync.
-- Titles are copied so the history survives pruning of removed items.
CREATE TABLE library_item_events (
    id                INTEGER PRIMARY KEY,
    server_id         INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    item_id           INTEGER REFERENCES library_items(id) ON DELETE SET NULL,
    ts                INTEGER NOT NULL,
    kind              TEXT NOT NULL,              -- added, removed, restored
    library_remote_id TEXT NOT NULL DEFAULT '',
    item_type         TEXT NOT NULL DEFAULT '',
    title             TEXT NOT NULL DEFAULT '',
    parent_title      TEXT NOT NULL DEFAULT '',
    season_number     INTEGER,
    episode_number    INTEGER,
    year              INTEGER
);
CREATE INDEX library_item_events_ts ON library_item_events(ts);
CREATE INDEX library_item_events_server_ts ON library_item_events(server_id, ts);

-- Sync state per server. A pass reads every library page by page; its
-- position is saved after each page so a restart resumes it.
CREATE TABLE library_sync (
    server_id        INTEGER PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
    enabled          INTEGER NOT NULL DEFAULT 1,
    generation       INTEGER NOT NULL DEFAULT 0,  -- current (or last) pass
    running          INTEGER NOT NULL DEFAULT 0,  -- a pass is in progress
    pass_started_at  INTEGER,
    last_complete_at INTEGER,
    last_attempt_at  INTEGER,
    complete_passes  INTEGER NOT NULL DEFAULT 0,
    baseline_at      INTEGER,                     -- first complete pass; additions before it are not announced
    items_seen       INTEGER NOT NULL DEFAULT 0,  -- items listed in the current pass
    items_total      INTEGER,                     -- sum of reported totals in the current pass, when known
    last_error       TEXT NOT NULL DEFAULT '',
    last_added       INTEGER NOT NULL DEFAULT 0,  -- additions found by the last complete pass
    last_removed     INTEGER NOT NULL DEFAULT 0
);

-- Per-library progress within the current pass.
CREATE TABLE library_sync_libraries (
    server_id         INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    library_remote_id TEXT NOT NULL,
    name              TEXT NOT NULL DEFAULT '',
    position          INTEGER NOT NULL DEFAULT 0, -- order within the pass
    generation        INTEGER NOT NULL,           -- pass this row belongs to
    cursor            TEXT NOT NULL DEFAULT '',
    done              INTEGER NOT NULL DEFAULT 0,
    items_seen        INTEGER NOT NULL DEFAULT 0,
    items_total       INTEGER,
    PRIMARY KEY (server_id, library_remote_id)
);
