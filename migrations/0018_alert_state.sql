-- Persistent alert state (docs/notifications.md#alert-state-across-restarts).
-- The notification engine and the automated rules engine keep cooldowns,
-- deduplication, open episodes and hold timers, pending escalations and the
-- last known state of agents and probe checks here, so a restart neither
-- sends an alert again nor loses one that was pending. Rows are written only
-- when that state changes (plus a checkpoint of long-running episodes at most
-- every 10 minutes and once at shutdown) and are pruned hourly by the owning
-- engine. Additive only.
CREATE TABLE alert_state (
    -- notify (notification rules) or rules (automated rules)
    engine     TEXT    NOT NULL,
    -- cooldown, dedup, edge, escalation, episode, hold, agent, check
    kind       TEXT    NOT NULL,
    -- notification_rules.id or rules.id; 0 when the state is not per rule
    rule_id    INTEGER NOT NULL DEFAULT 0,
    -- what the state is about within the rule, for example "agent:3|cpu"
    subject    TEXT    NOT NULL,
    -- the agent, probe check or server the state refers to, so it can be
    -- dropped when that is deleted; '' / 0 when none
    ref_kind   TEXT    NOT NULL DEFAULT '',
    ref_id     INTEGER NOT NULL DEFAULT 0,
    -- kind-specific JSON
    data       TEXT    NOT NULL DEFAULT '{}',
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (engine, kind, rule_id, subject)
) WITHOUT ROWID;

CREATE INDEX alert_state_ref ON alert_state(ref_kind, ref_id) WHERE ref_kind <> '';
CREATE INDEX alert_state_rule ON alert_state(engine, rule_id) WHERE rule_id <> 0;
