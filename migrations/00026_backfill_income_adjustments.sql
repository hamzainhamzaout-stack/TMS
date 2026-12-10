-- +goose Up
-- +goose StatementBegin

-- Earlier, a trip edit could set paid_amount with no income entry behind it.
-- Add one INCOME_ADJUSTMENT entry per trip for the difference, so paid_amount
-- equals the sum of the trip's income entries from now on.
INSERT INTO transactions (trip_id, amount, category, payment_method, notes, transaction_date, created_at)
SELECT
    t.id,
    COALESCE(t.paid_amount, 0) - COALESCE(inc.total, 0),
    'INCOME_ADJUSTMENT',
    'ADJUSTMENT',
    'Backfill: paid amount recorded before payments were tracked',
    NOW(),
    NOW()
FROM trip t
LEFT JOIN (
    SELECT trip_id, SUM(amount) AS total
    FROM transactions
    WHERE category IN ('INCOME_DEPOSIT', 'INCOME_FINAL', 'INCOME_ADJUSTMENT')
    GROUP BY trip_id
) inc ON inc.trip_id = t.id
WHERE COALESCE(t.paid_amount, 0) <> COALESCE(inc.total, 0);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DELETE FROM transactions
WHERE category = 'INCOME_ADJUSTMENT'
  AND notes = 'Backfill: paid amount recorded before payments were tracked';

-- +goose StatementEnd
