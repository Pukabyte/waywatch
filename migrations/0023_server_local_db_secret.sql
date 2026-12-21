-- A PostgreSQL connection URL for the local database option (Silo) contains a
-- password, so it is stored encrypted like the server credential. The redacted
-- form (no password) is kept alongside for display. local_db_path stays
-- SQLite paths only. Additive only.
ALTER TABLE servers ADD COLUMN local_db_enc BLOB;
ALTER TABLE servers ADD COLUMN local_db_redacted TEXT NOT NULL DEFAULT '';
