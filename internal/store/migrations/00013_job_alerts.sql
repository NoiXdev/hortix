-- +goose Up
-- The alert state of a job. failing_since is when the job's current failure
-- streak was first alerted, NULL while it is not failing; last_alert_at is
-- the newest run_failed or run_missed alert of the streak. A job without a
-- row is not failing. Times are Unix milliseconds.
CREATE TABLE job_alerts (
    agent_id      TEXT NOT NULL,
    job           TEXT NOT NULL,
    failing_since INTEGER NULL,
    last_alert_at INTEGER NULL,
    PRIMARY KEY (agent_id, job)
);

-- +goose Down
DROP TABLE job_alerts;
