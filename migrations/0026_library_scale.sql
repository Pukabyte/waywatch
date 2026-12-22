-- Large libraries (docs/performance.md): totals kept as items change, and
-- indexes that return a sorted page without reading every item. Derived data
-- only: nothing existing changes meaning.

-- ---------------------------------------------------------------- totals
--
-- Present items per server, library and format. Triggers move the counts with
-- every change to an item, whichever code made it, so they are always exact.
CREATE TABLE library_totals (
    server_id         INTEGER NOT NULL,
    library_remote_id TEXT    NOT NULL,
    item_type         TEXT    NOT NULL,
    resolution        TEXT    NOT NULL,
    video_codec       TEXT    NOT NULL,
    hdr               TEXT    NOT NULL,
    container         TEXT    NOT NULL,
    audio_codecs      TEXT    NOT NULL,
    items             INTEGER NOT NULL,
    items_with_size   INTEGER NOT NULL,
    size_bytes        INTEGER NOT NULL,
    runtime_ms        INTEGER NOT NULL,
    PRIMARY KEY (server_id, library_remote_id, item_type, resolution, video_codec, hdr, container, audio_codecs)
) WITHOUT ROWID;

-- Playable items (present and removed) by the UTC month they were added and
-- removed ('' = present), for the growth chart.
CREATE TABLE library_months (
    server_id INTEGER NOT NULL,
    added     TEXT    NOT NULL,  -- YYYY-MM
    removed   TEXT    NOT NULL,  -- YYYY-MM or ''
    items     INTEGER NOT NULL,
    PRIMARY KEY (server_id, added, removed)
) WITHOUT ROWID;

INSERT INTO library_totals
    SELECT server_id, library_remote_id, item_type, resolution, video_codec, hdr, container, audio_codecs,
        COUNT(*), COUNT(size_bytes), COALESCE(SUM(size_bytes), 0), COALESCE(SUM(runtime_ms), 0)
    FROM library_items WHERE removed_at IS NULL GROUP BY 1, 2, 3, 4, 5, 6, 7, 8;
INSERT INTO library_months
    SELECT server_id, strftime('%Y-%m', COALESCE(added_at, first_seen_at) / 1000, 'unixepoch'),
        COALESCE(strftime('%Y-%m', removed_at / 1000, 'unixepoch'), ''), COUNT(*)
    FROM library_items WHERE item_type <> 'series' GROUP BY 1, 2, 3;

CREATE TRIGGER library_totals_insert AFTER INSERT ON library_items WHEN NEW.removed_at IS NULL
BEGIN
    INSERT INTO library_totals VALUES (NEW.server_id, NEW.library_remote_id, NEW.item_type, NEW.resolution, NEW.video_codec, NEW.hdr,
        NEW.container, NEW.audio_codecs, 1, NEW.size_bytes IS NOT NULL, COALESCE(NEW.size_bytes, 0), COALESCE(NEW.runtime_ms, 0))
        ON CONFLICT DO UPDATE SET items = items + 1, items_with_size = items_with_size + excluded.items_with_size,
            size_bytes = size_bytes + excluded.size_bytes, runtime_ms = runtime_ms + excluded.runtime_ms;
END;

CREATE TRIGGER library_totals_delete AFTER DELETE ON library_items WHEN OLD.removed_at IS NULL
BEGIN
    UPDATE library_totals SET items = items - 1, items_with_size = items_with_size - (OLD.size_bytes IS NOT NULL),
        size_bytes = size_bytes - COALESCE(OLD.size_bytes, 0), runtime_ms = runtime_ms - COALESCE(OLD.runtime_ms, 0)
        WHERE server_id = OLD.server_id AND library_remote_id = OLD.library_remote_id AND item_type = OLD.item_type
          AND resolution = OLD.resolution AND video_codec = OLD.video_codec AND hdr = OLD.hdr AND container = OLD.container
          AND audio_codecs = OLD.audio_codecs;
    DELETE FROM library_totals
        WHERE server_id = OLD.server_id AND library_remote_id = OLD.library_remote_id AND item_type = OLD.item_type
          AND resolution = OLD.resolution AND video_codec = OLD.video_codec AND hdr = OLD.hdr AND container = OLD.container
          AND audio_codecs = OLD.audio_codecs AND items <= 0;
END;

CREATE TRIGGER library_totals_update AFTER UPDATE OF server_id, library_remote_id, item_type, resolution, video_codec, hdr, container,
    audio_codecs, size_bytes, runtime_ms, removed_at ON library_items
    WHEN OLD.library_remote_id IS NOT NEW.library_remote_id OR OLD.item_type IS NOT NEW.item_type OR OLD.resolution IS NOT NEW.resolution
      OR OLD.video_codec IS NOT NEW.video_codec OR OLD.hdr IS NOT NEW.hdr OR OLD.container IS NOT NEW.container
      OR OLD.audio_codecs IS NOT NEW.audio_codecs OR OLD.size_bytes IS NOT NEW.size_bytes OR OLD.runtime_ms IS NOT NEW.runtime_ms
      OR (OLD.removed_at IS NULL) <> (NEW.removed_at IS NULL) OR OLD.server_id <> NEW.server_id
BEGIN
    UPDATE library_totals SET items = items - 1, items_with_size = items_with_size - (OLD.size_bytes IS NOT NULL),
        size_bytes = size_bytes - COALESCE(OLD.size_bytes, 0), runtime_ms = runtime_ms - COALESCE(OLD.runtime_ms, 0)
        WHERE OLD.removed_at IS NULL
          AND server_id = OLD.server_id AND library_remote_id = OLD.library_remote_id AND item_type = OLD.item_type
          AND resolution = OLD.resolution AND video_codec = OLD.video_codec AND hdr = OLD.hdr AND container = OLD.container
          AND audio_codecs = OLD.audio_codecs;
    INSERT INTO library_totals SELECT NEW.server_id, NEW.library_remote_id, NEW.item_type, NEW.resolution, NEW.video_codec, NEW.hdr,
        NEW.container, NEW.audio_codecs, 1, NEW.size_bytes IS NOT NULL, COALESCE(NEW.size_bytes, 0), COALESCE(NEW.runtime_ms, 0)
        WHERE NEW.removed_at IS NULL
        ON CONFLICT DO UPDATE SET items = items + 1, items_with_size = items_with_size + excluded.items_with_size,
            size_bytes = size_bytes + excluded.size_bytes, runtime_ms = runtime_ms + excluded.runtime_ms;
    DELETE FROM library_totals
        WHERE server_id = OLD.server_id AND library_remote_id = OLD.library_remote_id AND item_type = OLD.item_type
          AND resolution = OLD.resolution AND video_codec = OLD.video_codec AND hdr = OLD.hdr AND container = OLD.container
          AND audio_codecs = OLD.audio_codecs AND items <= 0;
END;

CREATE TRIGGER library_months_insert AFTER INSERT ON library_items WHEN NEW.item_type <> 'series'
BEGIN
    INSERT INTO library_months VALUES (NEW.server_id, strftime('%Y-%m', COALESCE(NEW.added_at, NEW.first_seen_at) / 1000, 'unixepoch'),
        COALESCE(strftime('%Y-%m', NEW.removed_at / 1000, 'unixepoch'), ''), 1)
        ON CONFLICT DO UPDATE SET items = items + 1;
END;

CREATE TRIGGER library_months_delete AFTER DELETE ON library_items WHEN OLD.item_type <> 'series'
BEGIN
    UPDATE library_months SET items = items - 1
        WHERE server_id = OLD.server_id AND added = strftime('%Y-%m', COALESCE(OLD.added_at, OLD.first_seen_at) / 1000, 'unixepoch')
          AND removed = COALESCE(strftime('%Y-%m', OLD.removed_at / 1000, 'unixepoch'), '');
END;

CREATE TRIGGER library_months_update AFTER UPDATE OF server_id, item_type, added_at, first_seen_at, removed_at ON library_items
    WHEN OLD.item_type IS NOT NEW.item_type OR OLD.added_at IS NOT NEW.added_at OR OLD.first_seen_at IS NOT NEW.first_seen_at
      OR OLD.removed_at IS NOT NEW.removed_at OR OLD.server_id <> NEW.server_id
BEGIN
    UPDATE library_months SET items = items - 1
        WHERE OLD.item_type <> 'series'
          AND server_id = OLD.server_id AND added = strftime('%Y-%m', COALESCE(OLD.added_at, OLD.first_seen_at) / 1000, 'unixepoch')
          AND removed = COALESCE(strftime('%Y-%m', OLD.removed_at / 1000, 'unixepoch'), '');
    INSERT INTO library_months
        SELECT NEW.server_id, strftime('%Y-%m', COALESCE(NEW.added_at, NEW.first_seen_at) / 1000, 'unixepoch'),
            COALESCE(strftime('%Y-%m', NEW.removed_at / 1000, 'unixepoch'), ''), 1
        WHERE NEW.item_type <> 'series'
        ON CONFLICT DO UPDATE SET items = items + 1;
END;

-- ---------------------------------------------------------------- indexes
--
-- One per sortable column of the item list, over present playable items. The
-- trailing columns let filters, counts and storage sums be answered from the
-- index alone.
CREATE INDEX library_items_by_added ON library_items(COALESCE(added_at, first_seen_at), server_id, library_remote_id, item_type, size_bytes)
    WHERE removed_at IS NULL AND item_type <> 'series';
CREATE INDEX library_items_by_size ON library_items(size_bytes, server_id, item_type)
    WHERE removed_at IS NULL AND item_type <> 'series';
CREATE INDEX library_items_by_runtime ON library_items(runtime_ms, server_id, item_type)
    WHERE removed_at IS NULL AND item_type <> 'series';
CREATE INDEX library_items_by_title ON library_items(parent_title COLLATE NOCASE, season_number, episode_number, title COLLATE NOCASE,
    server_id, item_type) WHERE removed_at IS NULL AND item_type <> 'series';

-- Duplicate episodes are found in index order instead of sorting every
-- episode. Replaces library_items_parent, whose columns it starts with.
DROP INDEX library_items_parent;
CREATE INDEX library_items_parent ON library_items(server_id, parent_remote_id, season_number, episode_number, item_type, removed_at,
    size_bytes);
-- Duplicate movies are matched by id, or by title and year.
CREATE INDEX library_items_movies ON library_items(server_id, imdb_id, tmdb_id, tvdb_id, title, year)
    WHERE removed_at IS NULL AND item_type = 'movie';
