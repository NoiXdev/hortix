-- +goose Up
-- One row per restore the hub orchestrates, keyed by the restore id
-- (canonical lowercase UUID text). The archive comes from job's archives of
-- source_agent_id on target target_id (archive_key is relative to the
-- target's prefix); target_agent_id restores it. selection_json is the
-- chosen entries, plan_json the agent's plan (NULL until planned) and
-- steps_json the progress steps. state is 'planning', 'planned',
-- 'plan_failed', 'running', 'finished', 'failed' or 'interrupted'. The
-- age identity is never stored. Instants are unix milliseconds UTC;
-- started_at and finished_at are NULL until the restore starts and ends.
CREATE TABLE restores (
    id                   TEXT PRIMARY KEY,
    source_agent_id      TEXT NOT NULL,
    job                  TEXT NOT NULL,
    target_id            TEXT NOT NULL,
    archive_key          TEXT NOT NULL,
    target_agent_id      TEXT NOT NULL,
    selection_json       TEXT NOT NULL,
    state                TEXT NOT NULL,
    plan_json            TEXT,
    manifest_json        BLOB,
    steps_json           TEXT NOT NULL DEFAULT '[]',
    error                TEXT NOT NULL DEFAULT '',
    safety_archive_key   TEXT NOT NULL DEFAULT '',
    safety_manifest_json BLOB,
    left_stopped         INTEGER NOT NULL DEFAULT 0,
    created_by           TEXT NOT NULL,
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL,
    started_at           INTEGER,
    finished_at          INTEGER
);
CREATE INDEX restores_target_job ON restores(target_agent_id, job, created_at DESC);

-- +goose Down
DROP INDEX restores_target_job;
DROP TABLE restores;
