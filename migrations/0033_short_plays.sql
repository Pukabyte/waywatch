-- Short play attempts (docs/metrics.md#short-attempts). A finished play that
-- was watched for less than the configured minimum has state 'short' instead
-- of 'ended', so statistics, which read 'ended' plays, leave it out.
-- Existing plays are sorted in the background after the start
-- (internal/shortplays).

CREATE INDEX plays_short ON plays(media_user_id, started_at) WHERE state = 'short';

-- Peak concurrency skips short attempts: the state joins the covering index.
DROP INDEX plays_end_cover;
CREATE INDEX plays_end_cover ON plays(COALESCE(stopped_at, last_seen_at), started_at, server_id, state);
