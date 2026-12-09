-- +goose Up
-- Notification channels. A channel uses the columns of its type only: e-mail
-- rows keep webhook_url and signing_secret_sealed empty, webhook rows keep
-- the email_* columns and password_sealed empty. Sealed secrets are bound to
-- their row (AAD channel:<id>:password, channel:<id>:signing_secret); an
-- empty blob means no secret. events is a comma list, empty for every event;
-- email_to holds one address per line, since a display name may contain a
-- comma but no address a line break. email_port 0 picks the security's
-- default.
CREATE TABLE notification_channels (
    id                    TEXT PRIMARY KEY,
    name                  TEXT NOT NULL UNIQUE,
    type                  TEXT NOT NULL,
    language              TEXT NOT NULL DEFAULT 'en',
    events                TEXT NOT NULL DEFAULT '',
    email_host            TEXT NOT NULL DEFAULT '',
    email_security        TEXT NOT NULL DEFAULT '',
    email_username        TEXT NOT NULL DEFAULT '',
    email_from            TEXT NOT NULL DEFAULT '',
    email_to              TEXT NOT NULL DEFAULT '',
    webhook_url           TEXT NOT NULL DEFAULT '',
    email_port            INTEGER NOT NULL DEFAULT 0,
    password_sealed       BLOB NOT NULL DEFAULT x'',
    signing_secret_sealed BLOB NOT NULL DEFAULT x'',
    managed               INTEGER NOT NULL DEFAULT 0,
    config_removed        INTEGER NOT NULL DEFAULT 0,
    created_at            INTEGER NOT NULL,
    updated_at            INTEGER NOT NULL
);

-- The channels a policy routes its jobs' events to.
CREATE TABLE policy_channels (
    policy_id  TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
    channel_id TEXT NOT NULL REFERENCES notification_channels(id) ON DELETE RESTRICT,
    PRIMARY KEY (policy_id, channel_id)
);
CREATE INDEX policy_channels_channel_id ON policy_channels(channel_id);

-- +goose Down
DROP TABLE policy_channels;
DROP TABLE notification_channels;
