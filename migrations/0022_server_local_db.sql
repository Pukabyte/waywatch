-- Optional path to a media server's own SQLite database, read-only, for
-- adapters that can read library, user and history data directly
-- (docs/local-database.md). Empty means API only. Additive only.
ALTER TABLE servers ADD COLUMN local_db_path TEXT NOT NULL DEFAULT '';
