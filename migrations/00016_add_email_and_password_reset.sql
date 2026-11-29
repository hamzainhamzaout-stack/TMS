-- +goose Up
-- +goose StatementBegin

-- email is optional: only admins use it, to reset a forgotten password.
-- token_version goes up to log a user out everywhere (see GenerateNewAccessToken).
ALTER TABLE users
    ADD COLUMN email VARCHAR(255),
    ADD COLUMN token_version INTEGER NOT NULL DEFAULT 0;

CREATE UNIQUE INDEX users_email_unique ON users (LOWER(email));

-- One row per reset link. Only a hash of the token is stored, so someone who
-- can read the database still cannot use the links.
CREATE TABLE password_resets (
    id         SERIAL PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT NOW(),
    expires_at timestamptz NOT NULL,
    used_at    timestamptz
);

CREATE INDEX password_resets_user_created ON password_resets (user_id, created_at);

-- A new email waiting for its 6-digit code. At most one per user.
CREATE TABLE email_changes (
    user_id    uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    new_email  VARCHAR(255) NOT NULL,
    code_hash  TEXT NOT NULL,
    attempts   INTEGER NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT NOW(),
    expires_at timestamptz NOT NULL
);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE email_changes;
DROP TABLE password_resets;
ALTER TABLE users DROP COLUMN token_version, DROP COLUMN email;
-- +goose StatementEnd
