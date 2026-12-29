-- Which accounts played from which address (internal/people/shared.go),
-- answered from the index alone.
CREATE INDEX plays_ip_user ON plays(ip_address, media_user_id, started_at) WHERE ip_address <> '';
