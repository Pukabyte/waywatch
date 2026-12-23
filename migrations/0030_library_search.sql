-- Library text search (docs/performance.md, internal/library/search.go).
-- Derived data only: nothing existing changes meaning.
--
-- Item search ("q") matches a substring of the title or of the series (or
-- album) title. It read every title in the library. Now a trigram index
-- finds the items whose title holds every three-character piece of the
-- search text, and a short list of the distinct series titles finds the
-- episodes; the original LIKE condition then checks each candidate, so the
-- results are exactly those of the scan.

-- Item titles by item id. Contentless, without positions or sizes: about 17
-- bytes per item. Series titles are left out on purpose, since indexing one
-- for each of its episodes would add half as much again.
CREATE VIRTUAL TABLE library_search USING fts5(
    title, tokenize = 'trigram', detail = 'none', content = '', columnsize = 0
);

-- Every parent title of a present, indexed item, once. It may hold titles
-- no item has any more: they lead to no items. The items are found through
-- library_items_by_title.
CREATE TABLE library_search_parents (title TEXT PRIMARY KEY COLLATE NOCASE) WITHOUT ROWID;

-- Items whose entry in the two above is out of date. indexed is the title
-- library_search holds for the item (needed to remove it), NULL for none.
-- Triggers only add a row here, which keeps library syncs and removals
-- fast; the library service brings the index up to date in batches.
-- Searches check every queued item, or scan when there are many.
CREATE TABLE library_search_queue (id INTEGER PRIMARY KEY, indexed TEXT);

-- NOT EXISTS rather than INSERT OR IGNORE: see migration 0020.
CREATE TRIGGER library_search_insert AFTER INSERT ON library_items
BEGIN
    INSERT INTO library_search_queue(id) SELECT NEW.id
        WHERE NOT EXISTS (SELECT 1 FROM library_search_queue WHERE id = NEW.id);
END;

-- An item that was never indexed needs no more work.
CREATE TRIGGER library_search_delete AFTER DELETE ON library_items
BEGIN
    INSERT INTO library_search_queue(id, indexed) SELECT OLD.id, OLD.title
        WHERE NOT EXISTS (SELECT 1 FROM library_search_queue WHERE id = OLD.id);
    DELETE FROM library_search_queue WHERE id = OLD.id AND indexed IS NULL;
END;

-- The usual sync update (last_seen_at, seen_gen, missing_syncs) does not
-- fire this, and other metadata changes do not pass the condition. An item
-- that becomes present again may need its parent title listed again.
CREATE TRIGGER library_search_update AFTER UPDATE OF title, parent_title, item_type, removed_at ON library_items
    WHEN OLD.title IS NOT NEW.title OR OLD.parent_title IS NOT NEW.parent_title OR OLD.item_type IS NOT NEW.item_type
      OR (OLD.removed_at IS NOT NULL AND NEW.removed_at IS NULL)
BEGIN
    INSERT INTO library_search_queue(id, indexed) SELECT NEW.id, OLD.title
        WHERE NOT EXISTS (SELECT 1 FROM library_search_queue WHERE id = NEW.id);
END;

-- Existing items are indexed in the background after startup.
INSERT INTO library_search_queue(id) SELECT id FROM library_items ORDER BY id;
