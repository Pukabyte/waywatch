-- Smaller library tables (docs/performance.md, "Library database size").
--
-- No query needs these three: library_items_by_added and the indexes of 0026
-- and 0027 took over their work. Every synced item had to be written to them.
DROP INDEX library_items_added;
DROP INDEX library_items_present;
DROP INDEX library_item_tags_name;

-- Each genre and actor name once. kind: 0 actor, 1 genre. unused is set when
-- no item had the name, and cleared when an item gets it (internal/itemtags).
CREATE TABLE library_names (
    id     INTEGER PRIMARY KEY,
    kind   INTEGER NOT NULL CHECK (kind IN (0, 1)),
    name   TEXT    NOT NULL,
    unused INTEGER NOT NULL DEFAULT 0,
    UNIQUE (kind, name)
);

-- The names of each item. kind repeats the name's kind, so an item's genres
-- are found without looking up its actors; it takes one byte. name_id has no
-- foreign key: checking one would need a second index as large as the table.
CREATE TABLE library_item_names (
    item_id INTEGER NOT NULL REFERENCES library_items(id) ON DELETE CASCADE,
    kind    INTEGER NOT NULL CHECK (kind IN (0, 1)),
    name_id INTEGER NOT NULL,    -- library_names.id
    PRIMARY KEY (item_id, kind, name_id)
) WITHOUT ROWID;

-- library_item_tags stays until the rows in it are moved. That takes minutes
-- for a large library, so internal/itemtags does it in small steps after the
-- start, and queries read both tables. An item's names are always in one of
-- them, never both. Nothing is written to library_item_tags any more. A later
-- migration that drops it must first move any rows still in it.
