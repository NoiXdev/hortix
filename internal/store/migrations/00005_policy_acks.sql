-- +goose Up
-- The effective-policy revision the agent last acknowledged ('' = none).
ALTER TABLE agents ADD COLUMN policy_revision_acked TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agents DROP COLUMN policy_revision_acked;
