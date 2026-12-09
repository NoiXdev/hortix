-- +goose Up
-- The zone the agent evaluates schedules in, as its latest inventory reported
-- it; '' while unknown (no inventory yet, or an agent that does not report
-- one).
ALTER TABLE agents ADD COLUMN timezone TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agents DROP COLUMN timezone;
