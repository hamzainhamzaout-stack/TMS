-- +goose Up
-- +goose StatementBegin

INSERT INTO role (name) VALUES ('admin'), ('manager') ON CONFLICT (name) DO NOTHING;

-- users.role_id is ON DELETE CASCADE: deleting a role deletes its users.
-- Move everyone who is not an admin to manager BEFORE deleting the old roles.
UPDATE users
SET role_id = (SELECT id FROM role WHERE name = 'manager'),
    updated_at = NOW()
WHERE role_id NOT IN (SELECT id FROM role WHERE name IN ('admin', 'manager'));

DELETE FROM role WHERE name NOT IN ('admin', 'manager');

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

-- Who was a fleet_manager and who was a finance_manager is not recorded, so
-- every manager goes back to fleet_manager.
INSERT INTO role (name) VALUES ('fleet_manager'), ('finance_manager') ON CONFLICT (name) DO NOTHING;

UPDATE users
SET role_id = (SELECT id FROM role WHERE name = 'fleet_manager'),
    updated_at = NOW()
WHERE role_id = (SELECT id FROM role WHERE name = 'manager');

DELETE FROM role WHERE name = 'manager';

-- +goose StatementEnd
