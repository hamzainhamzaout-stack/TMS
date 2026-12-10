-- +goose NO TRANSACTION
-- +goose Up

-- A manual correction to a trip's paid amount, kept apart from real advance and
-- settlement payments. ADD VALUE runs outside a transaction so the next
-- migration can use the new value.
ALTER TYPE transaction_category ADD VALUE IF NOT EXISTS 'INCOME_ADJUSTMENT';

-- +goose Down

-- Postgres cannot remove a value from an enum. The value stays; nothing uses it
-- once 00026 is rolled back.
SELECT 1;
