-- +goose Up
-- One row per run an agent reported, keyed by the agent's run id (canonical
-- lowercase UUID text). Instants are unix milliseconds UTC; finished_at and
-- result_pb are NULL while the run is running. trigger is 'schedule' or
-- 'manual'; status is 'running', 'ok', 'partial', 'failed' or
-- 'skipped_busy'. result_pb is the marshalled RunResult.
CREATE TABLE runs (
    id           TEXT PRIMARY KEY,
    agent_id     TEXT NOT NULL REFERENCES agents(id),
    job          TEXT NOT NULL,
    "trigger"    TEXT NOT NULL,
    status       TEXT NOT NULL,
    started_at   INTEGER NOT NULL,
    finished_at  INTEGER,
    archive_name TEXT NOT NULL DEFAULT '',
    size_bytes   INTEGER NOT NULL DEFAULT 0,
    result_pb    BLOB,
    received_at  INTEGER NOT NULL
);
CREATE INDEX runs_agent_job_started ON runs(agent_id, job, started_at DESC);

-- +goose Down
DROP TABLE runs;
