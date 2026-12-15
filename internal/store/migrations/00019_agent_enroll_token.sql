-- +goose Up
-- The enrollment token an agent claimed; NULL for local agents and for
-- agents enrolled before tokens were linked. Revoking the agent revokes
-- this token too.
ALTER TABLE agents ADD COLUMN enroll_token_id TEXT;

-- +goose Down
ALTER TABLE agents DROP COLUMN enroll_token_id;
