-- +goose Up
-- An admin's release of a database credential to one job of one agent. The
-- hub hands a credential to an agent only for the jobs bound here, so naming
-- a credential id in a container label is no longer enough to get it.
-- Instants are unix milliseconds UTC.
CREATE TABLE credential_bindings (
    credential_id TEXT NOT NULL REFERENCES credentials(id) ON DELETE CASCADE,
    agent_id      TEXT NOT NULL REFERENCES agents(id),
    job           TEXT NOT NULL,
    created_at    INTEGER NOT NULL,
    PRIMARY KEY (credential_id, agent_id, job)
);
CREATE INDEX credential_bindings_agent_id ON credential_bindings(agent_id);

-- Keep existing setups working: every credential reference of a present job
-- of an active agent (the rule of catalog.presentJobs) is released as it
-- was before this migration.
INSERT OR IGNORE INTO credential_bindings (credential_id, agent_id, job, created_at)
SELECT DISTINCT json_extract(m.value, '$.credential'), j.agent_id, j.name,
       CAST(strftime('%s', 'now') AS INTEGER) * 1000
FROM jobs j
JOIN orphans o ON o.agent_id = j.agent_id AND o.updated_at = j.last_seen
JOIN agents a ON a.id = j.agent_id AND a.revoked_at IS NULL,
     json_each(j.inventory_json, '$.members') m
WHERE json_extract(m.value, '$.credential') IN (SELECT id FROM credentials);

-- +goose Down
DROP TABLE credential_bindings;
