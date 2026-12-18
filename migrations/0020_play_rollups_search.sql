-- Play rollups, history text search and history filter indexes
-- (docs/performance.md). Additive only: nothing existing changes meaning.

-- ---------------------------------------------------------------- rollups
--
-- Pre-aggregated finished plays, so long-range statistics do not read every
-- play. They are derived data: internal/rollups recomputes them from the
-- plays table, and statistics use them only where they are known to be
-- exact (see internal/rollups/plan.go). A play counts in the UTC hour, day
-- and month in which it started, like the statistics themselves.

-- Totals per UTC hour and server.
CREATE TABLE play_rollup_hours (
    hour           INTEGER NOT NULL,  -- start of the UTC hour, Unix ms
    server_id      INTEGER NOT NULL,
    plays          INTEGER NOT NULL,
    watched_ms     INTEGER NOT NULL,
    paused_ms      INTEGER NOT NULL,
    est_bytes      INTEGER NOT NULL,
    direct_play    INTEGER NOT NULL,
    direct_stream  INTEGER NOT NULL,
    transcode      INTEGER NOT NULL,
    unknown_method INTEGER NOT NULL,
    completed      INTEGER NOT NULL,
    abandoned      INTEGER NOT NULL,
    PRIMARY KEY (hour, server_id)
) WITHOUT ROWID;

-- Plays and watched time per UTC day (grain 1) or UTC calendar month
-- (grain 2), server and value of a dimension (user, client, device, item,
-- ...). label and extra are the largest display names seen, matching the
-- MAX() the statistics queries take.
CREATE TABLE play_rollups (
    dim        TEXT    NOT NULL,
    grain      INTEGER NOT NULL,
    start      INTEGER NOT NULL,  -- start of the UTC day or month, Unix ms
    server_id  INTEGER NOT NULL,
    key        TEXT    NOT NULL,
    label      TEXT    NOT NULL,
    extra      TEXT    NOT NULL,
    plays      INTEGER NOT NULL,
    watched_ms INTEGER NOT NULL,
    PRIMARY KEY (dim, grain, start, server_id, key)
) WITHOUT ROWID;

-- UTC days (grain 1) whose plays changed since their rollups were computed,
-- and months (grain 2) whose month rows are out of date. Readers compute
-- these periods from the plays instead.
CREATE TABLE play_rollup_dirty (
    grain INTEGER NOT NULL,
    start INTEGER NOT NULL,
    PRIMARY KEY (grain, start)
) WITHOUT ROWID;

-- Every change to a finished play marks its day, whichever code made it:
-- live plays ending, imports and their rollback, history deletion, privacy
-- deletion, forgetting a user (which clears media_user_id), retention
-- pruning and server removal (a cascade delete). Updates of plays that are
-- still active do not fire (WHEN), nor do updates of columns the rollups do
-- not read (UPDATE OF), such as blanking expired IP addresses.
--
-- The inserts skip days already marked with NOT EXISTS rather than INSERT
-- OR IGNORE: inside a trigger fired by a foreign key action (forgetting a
-- user, removing a server) SQLite replaces the trigger's conflict clause
-- with that of the outer statement, which aborts on a duplicate.
CREATE TRIGGER plays_rollup_insert AFTER INSERT ON plays WHEN NEW.state = 'ended'
BEGIN
    INSERT INTO play_rollup_dirty(grain, start)
        SELECT 1, NEW.started_at - NEW.started_at % 86400000
        WHERE NOT EXISTS (SELECT 1 FROM play_rollup_dirty WHERE grain = 1 AND start = NEW.started_at - NEW.started_at % 86400000);
END;

CREATE TRIGGER plays_rollup_delete AFTER DELETE ON plays WHEN OLD.state = 'ended'
BEGIN
    INSERT INTO play_rollup_dirty(grain, start)
        SELECT 1, OLD.started_at - OLD.started_at % 86400000
        WHERE NOT EXISTS (SELECT 1 FROM play_rollup_dirty WHERE grain = 1 AND start = OLD.started_at - OLD.started_at % 86400000);
END;

CREATE TRIGGER plays_rollup_update AFTER UPDATE OF
    state, started_at, server_id, media_user_id, device_id, user_name, item_remote_id, item_type, title, series_title,
    client, device_name, watched_ms, paused_ms, play_method, outcome, est_bytes, source_video_codec,
    source_width, source_height, stream_width, stream_height, transcode_reasons
    ON plays WHEN OLD.state = 'ended' OR NEW.state = 'ended'
BEGIN
    INSERT INTO play_rollup_dirty(grain, start)
        SELECT 1, OLD.started_at - OLD.started_at % 86400000
        WHERE OLD.state = 'ended'
          AND NOT EXISTS (SELECT 1 FROM play_rollup_dirty WHERE grain = 1 AND start = OLD.started_at - OLD.started_at % 86400000);
    INSERT INTO play_rollup_dirty(grain, start)
        SELECT 1, NEW.started_at - NEW.started_at % 86400000
        WHERE NEW.state = 'ended'
          AND NOT EXISTS (SELECT 1 FROM play_rollup_dirty WHERE grain = 1 AND start = NEW.started_at - NEW.started_at % 86400000);
END;

-- Existing history: every day with finished plays starts dirty; the
-- rollup worker fills them in the background after startup.
INSERT OR IGNORE INTO play_rollup_dirty(grain, start)
    SELECT DISTINCT 1, started_at - started_at % 86400000 FROM plays WHERE state = 'ended';

-- ---------------------------------------------------------------- search
--
-- History text search ("q") matches a substring of the title, series
-- title, user name or device name. A trigram index finds the plays that
-- contain every three-character piece of the search text; the original
-- LIKE condition then checks each candidate, so results are exactly those
-- of the LIKE scan. Contentless (no copy of the text), without positions
-- (detail=none) or sizes (columnsize=0) to keep it small. A contentless
-- index removes a row given the text it was indexed with, which the
-- triggers below pass from the old row.
CREATE VIRTUAL TABLE plays_search USING fts5(
    title, series_title, user_name, device_name,
    tokenize = 'trigram', detail = 'none', content = '', columnsize = 0
);

-- Plays not yet in plays_search. Adding to the trigram index row by row
-- writes a new index segment for every play (FTS5 flushes at each
-- statement), which made imports much slower; new and changed plays are
-- queued here instead and the rollup worker indexes the queue in batches
-- (internal/rollups). Searches also check every queued play, so results
-- never depend on the worker having run.
CREATE TABLE plays_search_queue (id INTEGER PRIMARY KEY);

CREATE TRIGGER plays_search_insert AFTER INSERT ON plays
BEGIN
    INSERT INTO plays_search_queue(id) SELECT NEW.id
        WHERE NOT EXISTS (SELECT 1 FROM plays_search_queue WHERE id = NEW.id);
END;

-- A queued play is not in the index yet: only an indexed one is removed.
CREATE TRIGGER plays_search_delete AFTER DELETE ON plays
BEGIN
    INSERT INTO plays_search(plays_search, rowid, title, series_title, user_name, device_name)
        SELECT 'delete', OLD.id, OLD.title, OLD.series_title, OLD.user_name, OLD.device_name
        WHERE NOT EXISTS (SELECT 1 FROM plays_search_queue WHERE id = OLD.id);
    DELETE FROM plays_search_queue WHERE id = OLD.id;
END;

-- Polls rewrite user and device names on every update; only real changes
-- touch the index: the old text is removed and the play queued again.
CREATE TRIGGER plays_search_update AFTER UPDATE OF title, series_title, user_name, device_name ON plays
    WHEN OLD.title IS NOT NEW.title OR OLD.series_title IS NOT NEW.series_title
      OR OLD.user_name IS NOT NEW.user_name OR OLD.device_name IS NOT NEW.device_name
BEGIN
    INSERT INTO plays_search(plays_search, rowid, title, series_title, user_name, device_name)
        SELECT 'delete', OLD.id, OLD.title, OLD.series_title, OLD.user_name, OLD.device_name
        WHERE NOT EXISTS (SELECT 1 FROM plays_search_queue WHERE id = OLD.id);
    INSERT INTO plays_search_queue(id) SELECT NEW.id
        WHERE NOT EXISTS (SELECT 1 FROM plays_search_queue WHERE id = NEW.id);
END;

INSERT INTO plays_search(rowid, title, series_title, user_name, device_name)
    SELECT id, title, series_title, user_name, device_name FROM plays;

-- ---------------------------------------------------------------- indexes

-- Top lists rank items from rollups, then count each listed item's
-- distinct users from the plays (distinct counts cannot be added up across
-- days). These covering partial indexes make that a short range read per
-- item. Written once, when a play ends or is imported.
CREATE INDEX plays_ended_item ON plays(server_id, item_type, item_remote_id, started_at, media_user_id) WHERE state = 'ended';
CREATE INDEX plays_ended_series ON plays(server_id, series_title, started_at, media_user_id) WHERE state = 'ended' AND item_type = 'episode';

-- History filtered by play method, media type or outcome. Without them
-- counting the matching plays read the whole table. Partial: finished
-- plays only (the default listing), written once when a play ends.
CREATE INDEX plays_ended_method ON plays(play_method, started_at) WHERE state = 'ended';
CREATE INDEX plays_ended_type ON plays(item_type, started_at) WHERE state = 'ended';
CREATE INDEX plays_ended_outcome ON plays(outcome, started_at) WHERE state = 'ended';

-- Peak concurrency reads the start and end of every play overlapping the
-- range. plays_end (migration 0014) found them but each row was then read
-- from the table; with the start and server in the index the query reads
-- the index alone (a year at 1M plays: about 0.8 s to 0.1 s). Active plays
-- move their entry on each poll, as they did in plays_end.
DROP INDEX plays_end;
CREATE INDEX plays_end_cover ON plays(COALESCE(stopped_at, last_seen_at), started_at, server_id);

-- The diagnostics overview counts suspected stalls, observation gaps and
-- method changes of every play in the period. Those events are a small
-- share of all play events; without this index each play's events were read
-- from the table to check their kind.
CREATE INDEX play_events_flags ON play_events(play_id, kind) WHERE kind IN ('stall_suspected', 'gap', 'method_change');

-- The overview's availability section counts plays interrupted because the
-- server went offline, per server. Few plays end that way; without this
-- index every play of the period was read to check its end reason.
CREATE INDEX plays_server_offline ON plays(server_id, started_at) WHERE end_reason = 'server_offline';
