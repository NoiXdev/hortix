-- +goose Up
-- The hub monitor's state. job_watch holds, per watched job, the scheduled
-- slot it waits for (expected_at) and the key it was computed under
-- (schedule_key: "<policy-id>|<schedule>|<time zone>"); a changed key starts
-- the watch over. agent_watch holds, per agent, the start of an outage that
-- was alerted (offline_since) and whether agent_offline was sent (notified).
-- Times are Unix milliseconds.
CREATE TABLE job_watch (
    agent_id     TEXT NOT NULL,
    job          TEXT NOT NULL,
    schedule_key TEXT NOT NULL,
    expected_at  INTEGER NOT NULL,
    PRIMARY KEY (agent_id, job)
);

CREATE TABLE agent_watch (
    agent_id      TEXT PRIMARY KEY,
    offline_since INTEGER NULL,
    notified      INTEGER NOT NULL DEFAULT 0
);

-- +goose Down
DROP TABLE agent_watch;
DROP TABLE job_watch;
