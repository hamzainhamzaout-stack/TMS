-- +goose Up
-- +goose StatementBegin

-- Existing logs become COMPLETED; new ones start as OPEN.
ALTER TABLE maintenance_logs
    ADD COLUMN status VARCHAR(20) NOT NULL DEFAULT 'COMPLETED'
        CHECK (status IN ('OPEN', 'COMPLETED')),
    ADD COLUMN completed_at TIMESTAMP;
ALTER TABLE maintenance_logs ALTER COLUMN status SET DEFAULT 'OPEN';

-- A car can have only one open job.
CREATE UNIQUE INDEX one_open_maintenance_per_car
    ON maintenance_logs (car_id) WHERE status = 'OPEN';

-- Links each maintenance expense to its job. NULL for other transactions and
-- for maintenance expenses created before this migration.
ALTER TABLE transactions
    ADD COLUMN maintenance_id INTEGER REFERENCES maintenance_logs (id);
CREATE INDEX idx_transactions_maintenance_id ON transactions (maintenance_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE transactions DROP COLUMN maintenance_id;
DROP INDEX one_open_maintenance_per_car;
ALTER TABLE maintenance_logs DROP COLUMN completed_at, DROP COLUMN status;
-- +goose StatementEnd
