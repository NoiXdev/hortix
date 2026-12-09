-- +goose Up
-- SFTP targets. A target uses the columns of its type only: S3 rows keep the
-- sftp_* columns empty and an empty private_key_sealed, SFTP rows keep the
-- s3_* columns empty and empty access_key_sealed and secret_key_sealed.
-- sftp_port 0 means 22.
ALTER TABLE targets ADD COLUMN sftp_host TEXT NOT NULL DEFAULT '';
ALTER TABLE targets ADD COLUMN sftp_port INTEGER NOT NULL DEFAULT 0;
ALTER TABLE targets ADD COLUMN sftp_user TEXT NOT NULL DEFAULT '';
ALTER TABLE targets ADD COLUMN sftp_path TEXT NOT NULL DEFAULT '';
ALTER TABLE targets ADD COLUMN sftp_host_key TEXT NOT NULL DEFAULT '';
ALTER TABLE targets ADD COLUMN private_key_sealed BLOB NOT NULL DEFAULT x'';

-- +goose Down
ALTER TABLE targets DROP COLUMN private_key_sealed;
ALTER TABLE targets DROP COLUMN sftp_host_key;
ALTER TABLE targets DROP COLUMN sftp_path;
ALTER TABLE targets DROP COLUMN sftp_user;
ALTER TABLE targets DROP COLUMN sftp_port;
ALTER TABLE targets DROP COLUMN sftp_host;
