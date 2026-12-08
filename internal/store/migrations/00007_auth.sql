-- +goose Up
-- Local hub users. Instants are unix milliseconds UTC; ids are canonical
-- lowercase UUID text. password_hash is an argon2id PHC string. managed = 1
-- marks a user that comes from the config file; disabled_at is set when a
-- managed user is no longer in the file.
CREATE TABLE users (
    id            TEXT PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL CHECK (role IN ('admin', 'viewer')),
    managed       INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    disabled_at   INTEGER
);

-- Browser sessions. Only sha256(token) is stored, never the token.
CREATE TABLE sessions (
    id_sha256  BLOB PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX sessions_user_id ON sessions(user_id);
CREATE INDEX sessions_expires_at ON sessions(expires_at);

-- Who did what. detail_json never carries secrets.
CREATE TABLE audit (
    id          INTEGER PRIMARY KEY,
    at          INTEGER NOT NULL,
    actor       TEXT NOT NULL,
    action      TEXT NOT NULL,
    object      TEXT NOT NULL,
    detail_json TEXT NOT NULL
);
CREATE INDEX audit_at ON audit(at);

-- +goose Down
DROP TABLE audit;
DROP TABLE sessions;
DROP TABLE users;
