-- +goose Up
-- Optional TOTP second factor. totp_secret_sealed is the base32 secret sealed
-- with the hub's secret key under the AAD 'user:<id>:totp'; it is set while a
-- setup is pending and while TOTP is enabled. totp_enabled_at (unix
-- milliseconds UTC) is set once the setup is confirmed. totp_last_step is
-- the newest 30 s step a code was accepted for; codes of that step or older
-- are refused, so no code works twice. totp_failures counts wrong codes
-- since the last accepted one, across login challenges; from the fifth on,
-- totp_locked_until (unix milliseconds UTC) refuses every code until then.
ALTER TABLE users ADD COLUMN totp_secret_sealed BLOB;
ALTER TABLE users ADD COLUMN totp_enabled_at INTEGER;
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN totp_failures INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN totp_locked_until INTEGER;

-- The second step of a TOTP login. Only sha256(challenge) is stored. A
-- challenge expires 5 minutes after the password step, is deleted once used
-- and after 5 wrong codes.
CREATE TABLE login_challenges (
    id_sha256  BLOB PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL,
    attempts   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX login_challenges_user_id ON login_challenges(user_id);
CREATE INDEX login_challenges_expires_at ON login_challenges(expires_at);

-- +goose Down
DROP TABLE login_challenges;
ALTER TABLE users DROP COLUMN totp_locked_until;
ALTER TABLE users DROP COLUMN totp_failures;
ALTER TABLE users DROP COLUMN totp_last_step;
ALTER TABLE users DROP COLUMN totp_enabled_at;
ALTER TABLE users DROP COLUMN totp_secret_sealed;
