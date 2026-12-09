-- +goose Up
-- The notification outbox: one row per event and channel. dedupe_key makes a
-- repeated event a no-op per channel. status is pending, sent or failed; a
-- pending row is due at next_attempt_at. last_attempt_at is the time of the
-- newest attempt (NULL before the first), last_error its error, cut and free
-- of secrets. event_json holds the event, never a secret; the message is
-- rendered at send time. Times are Unix milliseconds.
CREATE TABLE notify_outbox (
    id              TEXT PRIMARY KEY,
    channel_id      TEXT NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
    dedupe_key      TEXT NOT NULL,
    event_json      TEXT NOT NULL,
    status          TEXT NOT NULL,
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at INTEGER NOT NULL,
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    sent_at         INTEGER NULL,
    last_attempt_at INTEGER NULL,
    UNIQUE (dedupe_key, channel_id)
);
CREATE INDEX notify_outbox_due ON notify_outbox(status, next_attempt_at);
CREATE INDEX notify_outbox_channel ON notify_outbox(channel_id, last_attempt_at);

-- +goose Down
DROP TABLE notify_outbox;
