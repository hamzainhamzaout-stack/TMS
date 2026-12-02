-- +goose Up

-- Trip reference: typed in by people, optional, unique ignoring case.
ALTER TABLE trip ADD COLUMN reference VARCHAR(100);
CREATE UNIQUE INDEX trip_reference_unique ON trip (LOWER(reference)) WHERE reference IS NOT NULL;

-- Trip expenses: give each entry its own id so a trip can have the same
-- expense type more than once (e.g. two Food receipts).
ALTER TABLE trip_expenses DROP CONSTRAINT trip_expenses_pkey;
ALTER TABLE trip_expenses ADD COLUMN id SERIAL PRIMARY KEY;
CREATE INDEX idx_trip_expenses_trip_id ON trip_expenses (trip_id);

-- Fuel log: one row per fill-up. The car is required; the trip is optional so
-- fill-ups between trips can be logged too.
CREATE TABLE fuel_logs (
    id          SERIAL PRIMARY KEY,
    car_id      INTEGER NOT NULL REFERENCES cars (id),
    trip_id     INTEGER REFERENCES trip (id) ON DELETE SET NULL,
    driver_id   INTEGER REFERENCES driver (id) ON DELETE SET NULL,
    amount      NUMERIC NOT NULL CHECK (amount > 0),
    liters      NUMERIC CHECK (liters > 0),
    fuel_date   DATE NOT NULL DEFAULT CURRENT_DATE,
    receipt_url TEXT,
    notes       TEXT,
    created_by  UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at  TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at  TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_fuel_logs_car_id ON fuel_logs (car_id);
CREATE INDEX idx_fuel_logs_trip_id ON fuel_logs (trip_id);
CREATE INDEX idx_fuel_logs_driver_id ON fuel_logs (driver_id);
CREATE INDEX idx_fuel_logs_fuel_date ON fuel_logs (fuel_date);

-- +goose Down
DROP TABLE IF EXISTS fuel_logs;

-- Going back to one entry per expense type per trip fails if a trip has
-- duplicates; remove the extra rows first.
DROP INDEX IF EXISTS idx_trip_expenses_trip_id;
ALTER TABLE trip_expenses DROP CONSTRAINT trip_expenses_pkey;
ALTER TABLE trip_expenses DROP COLUMN id;
ALTER TABLE trip_expenses ADD CONSTRAINT trip_expenses_pkey PRIMARY KEY (trip_id, expenses_id);

DROP INDEX IF EXISTS trip_reference_unique;
ALTER TABLE trip DROP COLUMN IF EXISTS reference;
