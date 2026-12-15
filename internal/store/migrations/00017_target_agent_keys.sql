-- +goose Up
-- An agent's own login for a storage target. An agent with a row here gets
-- this login in place of the target's shared one, so an admin can give each
-- host a key that only reaches its own archives. The hub itself keeps using
-- the shared login. S3 rows set access_key_sealed and secret_key_sealed; SFTP
-- rows set private_key_sealed and optionally sftp_user ('' keeps the
-- target's user). Instants are unix milliseconds UTC.
CREATE TABLE target_agent_keys (
    target_id          TEXT NOT NULL REFERENCES targets(id) ON DELETE CASCADE,
    agent_id           TEXT NOT NULL REFERENCES agents(id),
    access_key_sealed  BLOB NOT NULL DEFAULT x'',
    secret_key_sealed  BLOB NOT NULL DEFAULT x'',
    sftp_user          TEXT NOT NULL DEFAULT '',
    private_key_sealed BLOB NOT NULL DEFAULT x'',
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL,
    PRIMARY KEY (target_id, agent_id)
);
CREATE INDEX target_agent_keys_agent_id ON target_agent_keys(agent_id);

-- +goose Down
DROP TABLE target_agent_keys;
