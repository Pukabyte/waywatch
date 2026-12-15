-- Privacy and data retention: indexes that keep pruning cheap.
--
-- Pruning deletes or rewrites rows in small batches selected by age. Without
-- these indexes every batch would scan the whole table.

-- server_checks is written on every poll; the existing index leads with
-- server_id, which an age-only query cannot use.
CREATE INDEX server_checks_ts ON server_checks(ts);

-- IP retention clears ip_address on old plays. The partial index only holds
-- rows that still have an address, so finished work drops out of it.
CREATE INDEX plays_ip_started ON plays(started_at) WHERE ip_address <> '';

-- Same for the IP column of the audit log.
CREATE INDEX audit_log_ip_ts ON audit_log(ts) WHERE ip <> '';

-- Library growth snapshots are pruned by day.
CREATE INDEX library_snapshots_day ON library_snapshots(day);
