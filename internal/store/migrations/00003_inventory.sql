-- +goose Up
-- Instants are unix milliseconds UTC. inventory_json and problems_json are
-- protojson. A job that disappears from an inventory keeps its row with
-- last_seen frozen; it is never deleted.
CREATE TABLE jobs (
    agent_id       TEXT NOT NULL REFERENCES agents(id),
    name           TEXT NOT NULL,
    inventory_json TEXT NOT NULL,
    problems_json  TEXT NOT NULL,
    first_seen     INTEGER NOT NULL,
    last_seen      INTEGER NOT NULL,
    PRIMARY KEY (agent_id, name)
);

-- One row per agent: containers that belong to no job (JSON array).
CREATE TABLE orphans (
    agent_id      TEXT PRIMARY KEY REFERENCES agents(id),
    problems_json TEXT NOT NULL,
    updated_at    INTEGER NOT NULL
);

-- +goose Down
DROP TABLE orphans;
DROP TABLE jobs;
