-- +goose Up
-- Instants are unix milliseconds UTC; booleans are 0/1. Sealed secrets are
-- secretbox ciphertexts bound to their row (AAD target:<id>:<field> or
-- credential:<id>). managed = the id comes from the config file;
-- config_removed = a managed item left the file but is still referenced.
CREATE TABLE targets (
    id                TEXT PRIMARY KEY,
    name              TEXT NOT NULL UNIQUE,
    type              TEXT NOT NULL,
    s3_endpoint       TEXT NOT NULL DEFAULT '',
    s3_region         TEXT NOT NULL DEFAULT '',
    s3_bucket         TEXT NOT NULL DEFAULT '',
    s3_prefix         TEXT NOT NULL DEFAULT '',
    s3_path_style     INTEGER NOT NULL DEFAULT 0,
    s3_insecure       INTEGER NOT NULL DEFAULT 0,
    access_key_sealed BLOB NOT NULL,
    secret_key_sealed BLOB NOT NULL,
    managed           INTEGER NOT NULL DEFAULT 0,
    config_removed    INTEGER NOT NULL DEFAULT 0,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL
);

CREATE TABLE policies (
    id             TEXT PRIMARY KEY,
    name           TEXT NOT NULL UNIQUE,
    schedule       TEXT NOT NULL,
    keep_last      INTEGER NOT NULL DEFAULT 0,
    keep_daily     INTEGER NOT NULL DEFAULT 0,
    keep_weekly    INTEGER NOT NULL DEFAULT 0,
    keep_monthly   INTEGER NOT NULL DEFAULT 0,
    is_default     INTEGER NOT NULL DEFAULT 0,
    managed        INTEGER NOT NULL DEFAULT 0,
    config_removed INTEGER NOT NULL DEFAULT 0,
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);
-- At most one default policy.
CREATE UNIQUE INDEX policies_single_default ON policies(is_default) WHERE is_default = 1;

-- A policy's targets in order.
CREATE TABLE policy_targets (
    policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
    target_id TEXT NOT NULL REFERENCES targets(id) ON DELETE RESTRICT,
    position  INTEGER NOT NULL,
    PRIMARY KEY (policy_id, position)
);
CREATE INDEX policy_targets_target_id ON policy_targets(target_id);

CREATE TABLE credentials (
    id              TEXT PRIMARY KEY,
    username        TEXT NOT NULL,
    password_sealed BLOB NOT NULL,
    managed         INTEGER NOT NULL DEFAULT 0,
    config_removed  INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

-- Explicit per-job policy; a job without a row uses the default policy.
-- SQLite cannot add a foreign key to the existing jobs table, so (agent_id,
-- job) is not tied to jobs.
CREATE TABLE job_policies (
    agent_id  TEXT NOT NULL REFERENCES agents(id),
    job       TEXT NOT NULL,
    policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE RESTRICT,
    PRIMARY KEY (agent_id, job)
);
CREATE INDEX job_policies_policy_id ON job_policies(policy_id);

-- +goose Down
DROP TABLE job_policies;
DROP TABLE credentials;
DROP TABLE policy_targets;
DROP TABLE policies;
DROP TABLE targets;
