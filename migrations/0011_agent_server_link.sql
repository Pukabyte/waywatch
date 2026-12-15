-- Optional link from a monitoring agent to the media server running on its
-- host. Alerts about the agent (host resources, agent offline) are routed
-- like that server's events and follow its maintenance windows. Agents
-- without a link are infrastructure-wide.

ALTER TABLE infra_agents ADD COLUMN server_id INTEGER REFERENCES servers(id) ON DELETE SET NULL;
CREATE INDEX infra_agents_server ON infra_agents(server_id);
