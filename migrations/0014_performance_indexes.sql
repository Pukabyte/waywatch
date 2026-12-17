-- Performance indexes (docs/performance.md). Additive only.

-- When a play ended (or was last seen, while it is still active). Peak
-- concurrency looks for plays that overlap a window: started before its end
-- and ended after its start. Without this index the "ended after" side could
-- not be searched, so every play that ever started before the window's end
-- (the whole history) was read. Ended plays write this entry once; active
-- plays move it on each poll, the same row update that already happens.
CREATE INDEX plays_end ON plays(COALESCE(stopped_at, last_seen_at));

-- History sorted by watched time ("most watched first"). Without it every
-- finished play was read and sorted for each page. Partial: only finished
-- plays are listed by default, and a play's watched time is final when it
-- ends, so polls of active plays never touch this index.
CREATE INDEX plays_ended_watched ON plays(watched_ms) WHERE state = 'ended';
