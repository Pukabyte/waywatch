-- The Requests page matches requests without a known id by title. This index
-- lets it read the titles of movies and series without reading the items.
-- removed_at is always NULL here, but SQLite needs it to skip the items.
CREATE INDEX library_items_requestable ON library_items(item_type, title, server_id, removed_at)
    WHERE removed_at IS NULL AND item_type IN ('movie','series');
