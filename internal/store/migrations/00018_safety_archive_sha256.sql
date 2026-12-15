-- +goose Up
-- The hex SHA-256 the agent reported for a restore's safety archive; '' for
-- restores finished before agents sent digests.
ALTER TABLE restores ADD COLUMN safety_archive_sha256 TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE restores DROP COLUMN safety_archive_sha256;
