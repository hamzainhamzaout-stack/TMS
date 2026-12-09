-- +goose Up
-- +goose StatementBegin

-- Cash moved between the company and the driver on a trip. Rows are only ever
-- added: a mistake is fixed with a new, negative entry that says why.
-- trip.driver_allowance and trip.returned_amount stay as running totals of these
-- rows; the AddTripCashEntry query changes both in one statement.
CREATE TYPE trip_cash_type AS ENUM ('ALLOWANCE', 'RETURN');

CREATE TABLE trip_cash_entries (
    id              SERIAL PRIMARY KEY,
    trip_id         INTEGER NOT NULL REFERENCES trip (id),
    entry_type      trip_cash_type NOT NULL,
    amount          NUMERIC NOT NULL CHECK (amount <> 0),
    notes           TEXT,
    created_by      UUID REFERENCES users (id) ON DELETE SET NULL,
    -- The name at the time, so the record still reads right if the user changes.
    created_by_name TEXT,
    created_at      TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_trip_cash_entries_trip_id ON trip_cash_entries (trip_id);

-- Every create, edit and delete of a trip expense or fuel log, with the row
-- before (old_data) and after (new_data).
CREATE TABLE finance_audit_log (
    id              BIGSERIAL PRIMARY KEY,
    entity_type     TEXT NOT NULL CHECK (entity_type IN ('trip_expense', 'fuel_log')),
    entity_id       INTEGER NOT NULL,
    trip_id         INTEGER,
    action          TEXT NOT NULL CHECK (action IN ('CREATE', 'UPDATE', 'DELETE')),
    old_data        JSONB,
    new_data        JSONB,
    changed_by      UUID REFERENCES users (id) ON DELETE SET NULL,
    changed_by_name TEXT,
    changed_at      TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_finance_audit_log_entity ON finance_audit_log (entity_type, entity_id);
CREATE INDEX idx_finance_audit_log_trip_id ON finance_audit_log (trip_id);

-- Both tables are history: the database refuses to edit or delete their rows.
-- (ON DELETE SET NULL on created_by/changed_by is the one change allowed.)
CREATE FUNCTION reject_ledger_change() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'UPDATE'
       AND (to_jsonb(NEW) - 'created_by' - 'changed_by') = (to_jsonb(OLD) - 'created_by' - 'changed_by') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION '% rows can not be changed or deleted; add a correcting entry instead', TG_TABLE_NAME;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trip_cash_entries_append_only
    BEFORE UPDATE OR DELETE ON trip_cash_entries
    FOR EACH ROW EXECUTE FUNCTION reject_ledger_change();

CREATE TRIGGER finance_audit_log_append_only
    BEFORE UPDATE OR DELETE ON finance_audit_log
    FOR EACH ROW EXECUTE FUNCTION reject_ledger_change();

-- Existing trips: their current totals become one opening entry each, since the
-- changes before this migration were not recorded.
INSERT INTO trip_cash_entries (trip_id, entry_type, amount, notes, created_by_name, created_at)
SELECT id, 'ALLOWANCE', driver_allowance, 'Opening balance: allowance before the ledger existed', 'system', created_at
FROM trip
WHERE driver_allowance <> 0;

INSERT INTO trip_cash_entries (trip_id, entry_type, amount, notes, created_by_name, created_at)
SELECT id, 'RETURN', returned_amount, 'Opening balance: returned money before the ledger existed', 'system', COALESCE(updated_at, created_at)
FROM trip
WHERE COALESCE(returned_amount, 0) <> 0;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS finance_audit_log;
DROP TABLE IF EXISTS trip_cash_entries;
DROP FUNCTION IF EXISTS reject_ledger_change();
DROP TYPE IF EXISTS trip_cash_type;
-- +goose StatementEnd
