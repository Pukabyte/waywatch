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

-- Statistics over finished plays (summary, time series, breakdowns by
-- server, provider, method and outcome, the /metrics totals) read only these
-- columns. As a covering index they no longer read whole play rows, which
-- are wide. Partial: a play enters it once, when it ends (or is imported);
-- polls of active plays never touch it.
CREATE INDEX plays_ended_stats ON plays(started_at, server_id, play_method, outcome, watched_ms, paused_ms, est_bytes, media_user_id)
    WHERE state = 'ended';

-- Play count and watched time per user (user list and user page). Without it
-- each user's plays were read row by row; for the most active users of a
-- large history that is tens of thousands of rows each. Partial and written
-- once, when a play ends, like the two above.
CREATE INDEX plays_ended_user ON plays(media_user_id, watched_ms) WHERE state = 'ended';
