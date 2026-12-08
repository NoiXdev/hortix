-- +goose Up
-- Instants are unix milliseconds UTC (NULL = unset); ids are canonical
-- lowercase UUID text; certificate serials are lowercase hex.
CREATE TABLE agents (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    version      TEXT NOT NULL DEFAULT '',
    enrolled_at  INTEGER NOT NULL,
    last_seen_at INTEGER,
    revoked_at   INTEGER
);

CREATE TABLE agent_certs (
    serial     TEXT PRIMARY KEY,
    agent_id   TEXT NOT NULL REFERENCES agents(id),
    not_after  INTEGER NOT NULL,
    revoked_at INTEGER
);
CREATE INDEX agent_certs_agent_id ON agent_certs(agent_id);

CREATE TABLE enroll_tokens (
    id            TEXT PRIMARY KEY,
    secret_sha256 BLOB NOT NULL,
    max_uses      INTEGER NOT NULL,
    uses          INTEGER NOT NULL DEFAULT 0,
    expires_at    INTEGER NOT NULL,
    created_by    TEXT NOT NULL,
    created_at    INTEGER NOT NULL,
    revoked_at    INTEGER
);

-- +goose Down
DROP TABLE enroll_tokens;
DROP TABLE agent_certs;
DROP TABLE agents;
