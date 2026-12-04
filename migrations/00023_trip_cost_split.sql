-- +goose Up

-- A trip's total cost is now fuel + trip expenses, worked out when it is read,
-- so the typed-in total_cost column goes. The cash handed to the driver moves to
-- driver_allowance; it and returned_amount are typed in and not part of any total.

ALTER TABLE trip ADD COLUMN driver_allowance NUMERIC NOT NULL DEFAULT 0;

-- total_cost was the cash given to the driver; trip-return took returned money
-- off it, so the original cash is total_cost + returned_amount.
UPDATE trip SET driver_allowance = total_cost + COALESCE(returned_amount, 0);

-- Creating a trip saved its cash as an expense transaction. That cash is not a
-- cost any more; driver_allowance keeps the amount.
DELETE FROM transactions
WHERE category = 'EXPENSE_TRIP' AND payment_method = 'system' AND notes = 'Initial trip cost';

ALTER TABLE trip DROP COLUMN total_cost;

-- +goose Down
ALTER TABLE trip ADD COLUMN total_cost NUMERIC;
UPDATE trip SET total_cost = driver_allowance - COALESCE(returned_amount, 0);
ALTER TABLE trip ALTER COLUMN total_cost SET NOT NULL;

INSERT INTO transactions (trip_id, amount, category, payment_method, handled_by, notes, transaction_date, created_at)
SELECT id, driver_allowance, 'EXPENSE_TRIP', 'system', approved_by, 'Initial trip cost', created_at, created_at
FROM trip;

ALTER TABLE trip DROP COLUMN driver_allowance;
