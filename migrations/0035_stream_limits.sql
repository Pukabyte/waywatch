-- How many streams and video transcodes a server is meant to carry at once,
-- entered by an administrator and shown on the Overview. 0 = no limit set.
ALTER TABLE servers ADD COLUMN max_streams INTEGER NOT NULL DEFAULT 0;
ALTER TABLE servers ADD COLUMN max_video_transcodes INTEGER NOT NULL DEFAULT 0;
