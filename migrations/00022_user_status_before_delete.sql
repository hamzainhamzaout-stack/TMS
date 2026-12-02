-- +goose Up

-- Remember a user's status when they are deleted, so a restore puts back the
-- right one: "active" users keep their password, "uninitialized" users still
-- log in with their one-time code. Users deleted before this column existed
-- have NULL here and are restored as "uninitialized" (an admin resets them).
ALTER TABLE users ADD COLUMN status_before_delete user_state;

-- +goose Down
ALTER TABLE users DROP COLUMN IF EXISTS status_before_delete;
