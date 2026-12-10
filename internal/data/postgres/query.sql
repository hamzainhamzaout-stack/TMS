-- name: CreateUser :one
INSERT INTO users(first_name, last_name, phone_number, password_hash, role_id, user_name)
VALUES($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: UserProfile :one
SELECT
  u.id,
  u.first_name,
  u.last_name,
  u.phone_number,
  u.status,
  u.created_at,
  u.updated_at,
  r.id AS role_id,
  r.name AS role_name,
  u.user_name AS user_name,
  u.email
FROM users u
JOIN role r ON u.role_id = r.id
WHERE u.id = $1;

-- name: IsTokenBlacklisted :one
SELECT EXISTS(SELECT 1 FROM blacklisted_tokens WHERE token = $1);

-- name: CreateRole :one
INSERT INTO role(name)
VALUES($1)
RETURNING *;

-- name: GetUserByPhoneNumber :one
SELECT *
FROM users
WHERE phone_number = $1;

-- name: GetUserByID :one
SELECT *
FROM users
WHERE id = $1;

-- name: GetUserByUserName :one
SELECT *
FROM users
WHERE user_name = $1;


-- name: GetUsers :many
SELECT *
FROM users
WHERE status <> 'deleted';

-- name: GetOTPByUserID :one
SELECT * FROM otps
WHERE user_id = $1 AND status = 'active'
ORDER BY created_at DESC
LIMIT 1;

-- name: UpdateUserStatus :one
UPDATE users
SET status = 'active'
WHERE id = $1
RETURNING *;

-- name: UpdateUserPassword :execrows
-- This also activates the account after a first login, so it must skip deleted
-- and deactivated users: otherwise changing their password would restore them.
UPDATE users
SET password_hash = $1, status='active', updated_at = NOW()
WHERE id = $2 AND status IN ('uninitialized', 'active');

-- name: AdminExists :one
SELECT EXISTS (
    SELECT 1 FROM users u JOIN role r ON r.id = u.role_id WHERE r.name = 'admin'
);

-- name: UpdateUserToUninitialized :exec
UPDATE users
SET password_hash = $1, status='uninitialized', updated_at = NOW()
WHERE id = $2;

-- name: BlacklistToken :exec
INSERT INTO blacklisted_tokens (token) VALUES ($1);

-- name: CreateOTP :one
INSERT INTO otps (user_id, otp_hash, expires_at, delivery_method)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: UpdateOTPStatus :exec
UPDATE otps
SET status = $1
WHERE id = $2;

-- name: InvalidateActiveOTPsForUser :exec
UPDATE otps
SET status = 'expired'
WHERE user_id = $1 AND status = 'active';

-- name: GetMyRole :one
SELECT
  r.id,
  r.name
FROM users u
JOIN role r ON u.role_id = r.id
WHERE u.id = $1;

-- name: GetRoles :many
SELECT
  r.id,
  r.name
FROM role r;

-- name: UpdateRole :one
UPDATE role
SET name = $2
WHERE id = $1
RETURNING *;

-- name: DeleteRole :exec
DELETE FROM role
WHERE id = $1;

-- name: CreateDriver :one
INSERT INTO driver(first_name, last_name, phone_number, license_number)
VALUES($1, $2, $3, $4)
RETURNING *;

-- name: UpdateDriver :one
UPDATE driver
SET
  first_name    = COALESCE($2, first_name),
  last_name     = COALESCE($3, last_name),
  phone_number  = COALESCE($4, phone_number),
  license_number= COALESCE($5, license_number),
  profile_picture_url = COALESCE($6, profile_picture_url),
  updated_at    = CURRENT_TIMESTAMP
WHERE id = $1
RETURNING *;

-- name: DeleteDriver :exec
UPDATE driver
SET status = 'inactive'
WHERE id = $1;

-- name: RestoreDriver :one
-- Undoes DeleteDriver. Only an inactive driver can be restored.
UPDATE driver
SET status = 'active', updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND status = 'inactive'
RETURNING *;

-- Locking the driver stops new trips and ledger entries from being added
-- until the transaction ends.
-- name: LockDriver :one
SELECT status FROM driver
WHERE id = $1
FOR UPDATE;

-- name: DriverHasHistory :one
SELECT (
    EXISTS (SELECT 1 FROM trip WHERE trip.driver_id = sqlc.arg('driver_id'))
    OR EXISTS (SELECT 1 FROM driver_ledger WHERE driver_ledger.driver_id = sqlc.arg('driver_id'))
    OR EXISTS (SELECT 1 FROM fuel_logs WHERE fuel_logs.driver_id = sqlc.arg('driver_id'))
)::bool AS has_history;

-- Also deletes the driver's trips, ledger and GPS data (ON DELETE CASCADE).
-- Always check DriverHasHistory first, in the same transaction as LockDriver.
-- name: PermanentlyDeleteDriver :exec
DELETE FROM driver
WHERE id = $1;

-- name: ListDrivers :many
SELECT *
FROM driver;

-- name: GetDriverByID :one
SELECT *
FROM driver
WHERE id = $1;

-- name: ListCars :many
SELECT *
FROM cars;

-- name: CreateCar :one
INSERT INTO cars(current_driver_id, license_plate, make, model, year, color, vin, fuel_type, transmission, mileage, status)
VALUES( $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING *;

-- name: UpdateCar :one
UPDATE cars
SET current_driver_id = $2, license_plate = $3, make = $4, model = $5, year = $6, color = $7, vin = $8, fuel_type = $9, transmission = $10, mileage = $11, status = $12
WHERE id = $1
RETURNING *;

-- name: UpdateCarPartial :one
UPDATE cars
SET
    current_driver_id = COALESCE(sqlc.narg('current_driver_id'), current_driver_id),
    license_plate     = COALESCE(sqlc.narg('license_plate'), license_plate),
    make              = COALESCE(sqlc.narg('make'), make),
    model             = COALESCE(sqlc.narg('model'), model),
    year              = COALESCE(sqlc.narg('year'), year),
    color             = COALESCE(sqlc.narg('color'), color),
    vin               = COALESCE(sqlc.narg('vin'), vin),
    fuel_type         = COALESCE(sqlc.narg('fuel_type'), fuel_type),
    transmission      = COALESCE(sqlc.narg('transmission'), transmission),
    mileage           = COALESCE(sqlc.narg('mileage'), mileage),
    status            = COALESCE(sqlc.narg('status'), status),
    updated_at        = NOW()
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: GetCarByID :one
SELECT *
FROM cars
WHERE id = $1;

-- name: UpdateCarStatus :one
UPDATE cars
SET status = $1
WHERE id = $2
RETURNING *;

-- name: DeleteCar :exec
UPDATE cars
SET status = 'inactive'
WHERE id = $1;

-- name: LockCar :one
SELECT status FROM cars
WHERE id = $1
FOR UPDATE;

-- name: CarHasMaintenance :one
-- Also counts fuel logs: they are the car's history too.
SELECT (
    EXISTS (SELECT 1 FROM maintenance_logs WHERE maintenance_logs.car_id = $1)
    OR EXISTS (SELECT 1 FROM fuel_logs WHERE fuel_logs.car_id = $1)
    OR EXISTS (SELECT 1 FROM trip WHERE trip.car_id = $1)
)::bool AS has_history;

-- maintenance_logs.car_id has no foreign key, so always check CarHasMaintenance
-- first, in the same transaction as LockCar.
-- name: PermanentlyDeleteCar :exec
DELETE FROM cars
WHERE id = $1;

-- ReleaseDriverFromOtherCars: a driver has one car, so before giving them car_id,
-- take them off any other car. A car left without a driver goes back to available.
-- name: ReleaseDriverFromOtherCars :exec
UPDATE cars
SET current_driver_id = NULL,
    status = CASE WHEN status = 'in_use' THEN 'available' ELSE status END,
    updated_at = NOW()
WHERE current_driver_id = sqlc.arg('driver_id')
  AND id <> sqlc.arg('car_id');

-- name: ChangeCarDriver :exec
UPDATE cars
SET current_driver_id = $1
WHERE id = $2
RETURNING *;

-- name: CreateTrip :one
-- car_id is the driver's current car (NULL if they have none); one car per driver.
-- driver_allowance starts at 0: CreateTrip then adds the first allowance entry.
INSERT INTO trip(driver_id, approved_by, origin, destination, departure_time, arrival_time, items, total_quote, item_weight, co_driver_name, client_name, client_phone_number, settlement_due_date, status, reference, car_id)
VALUES($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
       (SELECT cars.id FROM cars WHERE cars.current_driver_id = $1))
RETURNING *;

-- name: AddExpensesToTrip :exec
INSERT INTO trip_expenses(trip_id, expenses_id)
VALUES($1, $2);

-- name: GetTrips :many
SELECT
  t.*,
  -- total_cost = fuel + trip expenses. driver_allowance and returned_amount are not part of it.
  (SELECT COALESCE(SUM(f.amount), 0) FROM fuel_logs f WHERE f.trip_id = t.id)::float8 AS fuel_total,
  (SELECT COALESCE(SUM(te.cost), 0) FROM trip_expenses te WHERE te.trip_id = t.id)::float8 AS expenses_total,
  ((SELECT COALESCE(SUM(f.amount), 0) FROM fuel_logs f WHERE f.trip_id = t.id)
   + (SELECT COALESCE(SUM(te.cost), 0) FROM trip_expenses te WHERE te.trip_id = t.id))::float8 AS total_cost
FROM trip t
ORDER BY t.id DESC;

-- name: GetTripsByDriver :many
SELECT
  t.*,
  -- total_cost = fuel + trip expenses. driver_allowance and returned_amount are not part of it.
  (SELECT COALESCE(SUM(f.amount), 0) FROM fuel_logs f WHERE f.trip_id = t.id)::float8 AS fuel_total,
  (SELECT COALESCE(SUM(te.cost), 0) FROM trip_expenses te WHERE te.trip_id = t.id)::float8 AS expenses_total,
  ((SELECT COALESCE(SUM(f.amount), 0) FROM fuel_logs f WHERE f.trip_id = t.id)
   + (SELECT COALESCE(SUM(te.cost), 0) FROM trip_expenses te WHERE te.trip_id = t.id))::float8 AS total_cost
FROM trip t
WHERE t.driver_id = $1
ORDER BY t.id DESC;

-- name: UpdateTripDriver :one
UPDATE trip
SET driver_id = $2
WHERE id = $1
RETURNING *;

-- -- name: updatetrip :one
-- UPDATE trip
-- SET total_cost = $2, approved_by = $3, created_at = $4, updated_at = $5
-- WHERE id = $1
-- RETURNING *;

-- name: DeleteTrip :exec
UPDATE trip
SET isActive = false
WHERE id = $1;

-- name: UpdateTripReceiptURL :exec
UPDATE trip
SET receipt_url = $2
WHERE id = $1;


-- name: CreateExpenseType :one
INSERT INTO expenses(name)
VALUES($1)
RETURNING *;

-- name: GetExpenseTypes :many
SELECT *
FROM expenses;

-- name: UpdateExpenseType :one
UPDATE expenses
SET name = $2
WHERE id = $1
RETURNING *;

-- name: DeleteExpenseType :exec
DELETE FROM expenses
WHERE id = $1;

-- name: GetTripDetail :one
SELECT
  t.*,
  d.first_name AS driver_first_name,
  d.last_name AS driver_last_name,
  COALESCE(
    (SELECT json_agg(
      json_build_object(
        'id', te.id,
        'expense_id', te.expenses_id,
        'expense_name', e.name,
        'cost', te.cost,
        'receipt_url', te.receipt_url,
        'remark', te.remark,
        'transaction_date', te.transaction_date
      )
    )
    FROM trip_expenses te
    JOIN expenses e ON te.expenses_id = e.id
    WHERE te.trip_id = t.id),
    '[]'::json
  ) AS expenses,
  -- total_cost = fuel + trip expenses. driver_allowance and returned_amount are not part of it.
  (SELECT COALESCE(SUM(f.amount), 0) FROM fuel_logs f WHERE f.trip_id = t.id)::float8 AS fuel_total,
  (SELECT COALESCE(SUM(te.cost), 0) FROM trip_expenses te WHERE te.trip_id = t.id)::float8 AS expenses_total,
  ((SELECT COALESCE(SUM(f.amount), 0) FROM fuel_logs f WHERE f.trip_id = t.id)
   + (SELECT COALESCE(SUM(te.cost), 0) FROM trip_expenses te WHERE te.trip_id = t.id))::float8 AS total_cost,
  -- What the driver should hand back: allowance minus trip expenses. Negative
  -- means the driver spent more than the allowance.
  (COALESCE(t.driver_allowance, 0)
   - (SELECT COALESCE(SUM(te.cost), 0) FROM trip_expenses te WHERE te.trip_id = t.id))::float8 AS amount_to_return,
  -- What the client has paid: the sum of the trip's income entries (advances,
  -- settlements and adjustments). Every paid_amount change writes one, so a
  -- difference from paid_amount means something is wrong and should show.
  (SELECT COALESCE(SUM(tr.amount), 0) FROM transactions tr
   WHERE tr.trip_id = t.id
     AND tr.category IN ('INCOME_DEPOSIT', 'INCOME_FINAL', 'INCOME_ADJUSTMENT'))::float8 AS received_amount,
  -- What the client still owes: quote minus received. Negative means overpaid.
  (COALESCE(t.total_quote, 0)
   - (SELECT COALESCE(SUM(tr.amount), 0) FROM transactions tr
      WHERE tr.trip_id = t.id
        AND tr.category IN ('INCOME_DEPOSIT', 'INCOME_FINAL', 'INCOME_ADJUSTMENT')))::float8 AS outstanding_amount,
  COALESCE(
    (SELECT json_agg(x ORDER BY x.expense_name) FROM (
       SELECT te.expenses_id AS expense_id, e.name AS expense_name,
              COUNT(*) AS count, SUM(te.cost)::float8 AS total
       FROM trip_expenses te
       JOIN expenses e ON e.id = te.expenses_id
       WHERE te.trip_id = t.id
       GROUP BY te.expenses_id, e.name) x),
    '[]'::json
  ) AS expense_totals,
  COALESCE(
    (SELECT json_agg(
      json_build_object(
        'id', tr.id,
        'amount', tr.amount,
        'category', tr.category,
        'payment_method', tr.payment_method,
        'notes', tr.notes,
        'transaction_date', tr.transaction_date,
        'created_at', tr.created_at,
        'receiver_name', tr.handler_name,
        'creator', json_build_object(
          'id', tr.handled_by,
          'name', u.first_name || ' ' || u.last_name
        )
      ) ORDER BY tr.transaction_date, tr.id
    )
    FROM transactions tr
    -- LEFT JOIN: backfilled adjustments have no creator and must still show.
    LEFT JOIN users u ON tr.handled_by = u.id
    WHERE tr.trip_id = t.id
      AND tr.category IN ('INCOME_DEPOSIT', 'INCOME_FINAL', 'INCOME_ADJUSTMENT')),
    '[]'::json
  ) AS incomes,
  -- Every allowance and return entry, oldest first. driver_allowance and
  -- returned_amount are their totals.
  COALESCE(
    (SELECT json_agg(ce ORDER BY ce.created_at, ce.id)
     FROM trip_cash_entries ce WHERE ce.trip_id = t.id),
    '[]'::json
  ) AS cash_entries
FROM trip t
JOIN driver d ON t.driver_id = d.id
WHERE t.id = $1;

-- name: GetDashboardCounts :one
SELECT
    COALESCE((SELECT COUNT(*) FROM driver), 0) AS driver_count,
    COALESCE((SELECT COUNT(*) FROM cars), 0) AS car_count,
    COALESCE((SELECT COUNT(*) FROM expenses), 0) AS expense_type_count,
    COALESCE((SELECT COUNT(*) FROM trip), 0) AS trip_count,
    COALESCE((SELECT COUNT(*) FROM driver WHERE status = 'active'), 0) AS active_driver_count,
    COALESCE((SELECT COUNT(*) FROM trip WHERE isActive), 0) AS active_trips_count;

-- name: UpdateUserProfile :one
UPDATE users
SET
    first_name = COALESCE(sqlc.narg(first_name), first_name),
    last_name = COALESCE(sqlc.narg(last_name), last_name)
WHERE
    id = $1
RETURNING *;

-- name: TripExists :one
SELECT EXISTS (SELECT 1 FROM trip WHERE id = $1);

-- name: ListTripExpenses :many
-- A trip's expense entries; expense_id 0 means every expense type.
SELECT te.id, te.trip_id, te.expenses_id AS expense_id, e.name AS expense_name,
       te.cost::float8 AS cost, te.receipt_url, te.remark, te.transaction_date
FROM trip_expenses te
JOIN expenses e ON e.id = te.expenses_id
WHERE te.trip_id = sqlc.arg('trip_id')
  AND (sqlc.arg('expense_id')::int = 0 OR te.expenses_id = sqlc.arg('expense_id')::int)
ORDER BY te.transaction_date DESC NULLS LAST, te.id DESC;

-- name: CreateTripExpense :one
INSERT INTO trip_expenses(trip_id, expenses_id, cost, receipt_url, remark, transaction_date)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: CreateTransaction :one
INSERT INTO transactions (
    trip_id,
    amount,
    category,
    payment_method,
    handled_by,
    handler_name,
    notes,
    transaction_date
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8
) RETURNING *;

-- name: UpdateTransaction :one
UPDATE transactions
SET
    amount = COALESCE($2, amount),
    payment_method = COALESCE($3, payment_method),
    notes = COALESCE($4, notes),
    transaction_date = COALESCE($5, transaction_date)
WHERE id = $1
RETURNING *;

-- name: GetTransaction :one
SELECT * FROM transactions WHERE id = $1;

-- name: UpdateTripPaymentState :exec
UPDATE trip
SET
    paid_amount = paid_amount + $2,
    payment_status = CASE
        WHEN (paid_amount + $2) >= total_quote THEN 'PAID'::payment_status
        ELSE 'PARTIAL'::payment_status
    END,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1;
-- name: CreateMaintenance :one
INSERT INTO maintenance_logs (car_id, maintenance_type, cost, description, maintenance_name)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: CreateMaintenanceExpense :exec
INSERT INTO transactions (maintenance_id, amount, category, payment_method, handled_by, notes, transaction_date)
VALUES (
    sqlc.arg('maintenance_id')::int,
    sqlc.arg('amount'),
    'EXPENSE_MAINTENANCE',
    sqlc.arg('payment_method'),
    sqlc.arg('handled_by'),
    sqlc.arg('notes'),
    CURRENT_TIMESTAMP
);

-- name: ListMaintenanceExpenses :many
SELECT * FROM transactions
WHERE maintenance_id = ANY(sqlc.arg('job_ids')::int[])
ORDER BY id;

-- Jobs created before migration 00017 keep their price in cost and have no
-- linked transactions. Newer jobs have cost 0, so nothing is counted twice.
-- name: GetMaintenanceJob :one
SELECT m.*, (m.cost + COALESCE(SUM(t.amount), 0))::float8 AS total_cost
FROM maintenance_logs m
LEFT JOIN transactions t ON t.maintenance_id = m.id
WHERE m.id = $1
GROUP BY m.id;

-- name: ListMaintenanceJobs :many
SELECT m.*, (m.cost + COALESCE(SUM(t.amount), 0))::float8 AS total_cost
FROM maintenance_logs m
LEFT JOIN transactions t ON t.maintenance_id = m.id
WHERE sqlc.narg('car_id')::int IS NULL OR m.car_id = sqlc.narg('car_id')::int
GROUP BY m.id
ORDER BY m.id DESC;

-- name: CompleteMaintenanceJob :execrows
UPDATE maintenance_logs
SET status = 'COMPLETED', completed_at = CURRENT_TIMESTAMP
WHERE id = $1 AND status = 'OPEN';

-- The expense must belong to the job, so no other transaction can be changed.
-- name: UpdateMaintenanceExpense :execrows
UPDATE transactions
SET
    amount = COALESCE(sqlc.narg('amount')::numeric, amount),
    payment_method = COALESCE(sqlc.narg('payment_method'), payment_method),
    notes = COALESCE(sqlc.narg('notes'), notes)
WHERE id = sqlc.arg('id') AND maintenance_id = sqlc.arg('maintenance_id')::int;

-- name: DeleteMaintenanceExpense :execrows
DELETE FROM transactions
WHERE id = sqlc.arg('id') AND maintenance_id = sqlc.arg('maintenance_id')::int;

-- name: ReleaseCarFromMaintenance :exec
UPDATE cars
SET status = 'available'
WHERE id = $1 AND status = 'maintenance';

-- name: GetFinancialSummary :one
-- TODO: maintenance_cost should be calculated from the maintenance_logs table.
-- Fuel counts every fuel log, also fill-ups not tied to a trip. Driver allowance
-- and returned money are not costs.
SELECT
    COALESCE(SUM(CASE WHEN category IN ('INCOME_DEPOSIT', 'INCOME_FINAL', 'INCOME_ADJUSTMENT') THEN amount ELSE 0 END), 0) AS total_revenue,
    COALESCE(SUM(CASE WHEN category = 'EXPENSE_MAINTENANCE' THEN amount ELSE 0 END), 0) AS maintenance_cost,
    COALESCE(SUM(CASE WHEN category = 'EXPENSE_DRIVER_PAYROLL' THEN amount ELSE 0 END), 0) AS driver_payroll,
    (SELECT COALESCE(SUM(amount), 0) FROM fuel_logs)::float8 AS fuel_cost,
    (SELECT COALESCE(SUM(cost), 0) FROM trip_expenses)::float8 AS trip_expenses
FROM
    transactions;

-- name: GetTripProfitability :one
-- The trip's total cost is fuel + trip expenses; the service adds them up.
SELECT
    t.id AS trip_id,
    (SELECT COALESCE(SUM(tx.amount), 0) FROM transactions tx
     WHERE tx.trip_id = t.id
       AND tx.category IN ('INCOME_DEPOSIT', 'INCOME_FINAL', 'INCOME_ADJUSTMENT'))::float8 AS total_revenue,
    (SELECT COALESCE(SUM(f.amount), 0) FROM fuel_logs f WHERE f.trip_id = t.id)::float8 AS fuel_cost,
    (SELECT COALESCE(SUM(te.cost), 0) FROM trip_expenses te WHERE te.trip_id = t.id)::float8 AS trip_expenses
FROM trip t
WHERE t.id = $1;


-- name: GetTripTransactionDetail :one
SELECT *
FROM transactions
WHERE trip_id = $1;

-- name: DriverLedger :one
INSERT INTO driver_ledger (driver_id, entry_type, amount, related_trip_id, notes)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetDriverLedger :many
SELECT *
FROM driver_ledger
WHERE driver_id = $1;

-- name: GetDriverDetail :one
SELECT
    d.*,
    c.license_plate,
    COALESCE(
        JSON_AGG(dl ORDER BY dl.created_at)
        FILTER (WHERE dl.id IS NOT NULL),
        '[]'
    ) AS ledger_entries
FROM driver d
LEFT JOIN cars c ON d.id = c.current_driver_id
LEFT JOIN driver_ledger dl ON d.id = dl.driver_id
WHERE d.id = $1
GROUP BY d.id, c.license_plate;

-- name: UpdateUser :one
UPDATE users
SET
  first_name    = COALESCE($2, first_name),
  last_name     = COALESCE($3, last_name),
  phone_number  = COALESCE($4, phone_number),
  role_id       = $5,
  updated_at    = CURRENT_TIMESTAMP
WHERE id = $1
RETURNING *;

-- name: DeleteUser :exec
-- Soft delete. The old status is kept so RestoreUser can put it back.
UPDATE users
SET status_before_delete = status,
    status = 'deleted',
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND status <> 'deleted';

-- name: GetDeletedUsers :many
SELECT *
FROM users
WHERE status = 'deleted';

-- name: RestoreUser :one
-- Puts back the status the user had before being deleted. Users deleted before
-- that was recorded come back as uninitialized, so an admin must reset them.
UPDATE users
SET status = COALESCE(status_before_delete, 'uninitialized'),
    status_before_delete = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND status = 'deleted'
RETURNING *;

-- -- name: UpdateTrip :one
-- UPDATE trip
-- SET
--     total_cost = COALESCE(total_cost, $2),
--     approved_by = $3,
--     created_at = $4,
--     updated_at = $5
-- WHERE id = $1
-- RETURNING *;

-- name: UpdateTrip :one
-- driver_allowance and returned_amount are not set here: they change only
-- through AddTripCashEntry, so every change is recorded.
UPDATE trip
SET
    driver_id           = COALESCE($2, driver_id),
    receipt_url         = COALESCE($3, receipt_url),
    approved_by         = COALESCE($4, approved_by),
    client_name         = COALESCE($5, client_name),
    total_quote         = COALESCE($6, total_quote),
    paid_amount         = COALESCE($7, paid_amount),
    -- A new quote or paid amount changes what is owed, so the payment status is
    -- worked out again. In SET, a bare column name is the value before this update.
    payment_status      = CASE
        WHEN $6 IS NULL AND $7 IS NULL THEN COALESCE($8, payment_status)
        WHEN COALESCE($7, paid_amount, 0) > 0
         AND COALESCE($7, paid_amount, 0) >= COALESCE($6, total_quote, 0) THEN 'PAID'::payment_status
        WHEN COALESCE($7, paid_amount, 0) > 0 THEN 'PARTIAL'::payment_status
        ELSE 'PENDING'::payment_status
    END,
    -- A COMPLETED trip that owes money again (its quote was raised above what
    -- was paid) goes back to DELIVERED. A quote of 0 or NULL never owes money.
    status              = CASE
        WHEN trip.status = 'COMPLETED'
         AND COALESCE($6, total_quote, 0) > COALESCE($7, paid_amount, 0)
            THEN 'DELIVERED'::trip_status
        ELSE COALESCE($9, status)
    END,
    origin              = COALESCE($10, origin),
    destination         = COALESCE($11, destination),
    departure_time      = COALESCE($12, departure_time),
    arrival_time        = COALESCE($13, arrival_time),
    items               = COALESCE($14, items),
    client_phone_number = COALESCE($15, client_phone_number),
    updated_at          = NOW(),
    item_weight         = COALESCE($16, item_weight),
    co_driver_name      = COALESCE($17, co_driver_name),
    settlement_due_date = COALESCE($18, settlement_due_date),
    reference           = COALESCE($19, reference),
    -- An open trip moved to another driver uses that driver's car.
    -- Finished trips keep the car they were done with.
    car_id              = CASE
        WHEN $2 IS DISTINCT FROM trip.driver_id AND trip.status IN ('PLANNED', 'IN_TRANSIT')
            THEN (SELECT cars.id FROM cars WHERE cars.current_driver_id = $2)
        ELSE trip.car_id
    END
WHERE trip.id = $1
RETURNING *;

-- DriverHasOpenTrip: a driver (and their car) is busy while they have an active
-- PLANNED or IN_TRANSIT trip. except_trip_id skips the trip being edited; pass 0 for none.
-- name: DriverHasOpenTrip :one
SELECT EXISTS (
    SELECT 1 FROM trip
    WHERE driver_id = sqlc.arg('driver_id')
      AND id <> sqlc.arg('except_trip_id')
      AND isactive = TRUE
      AND status IN ('PLANNED', 'IN_TRANSIT')
) AS busy;

-- name: UpdateTripState :one
UPDATE trip
SET status = $2, updated_at = NOW()
WHERE id = $1 AND isactive = TRUE
RETURNING *;

-- name: CompleteTrip :one
-- Marks the trip COMPLETED only if the client has paid the full quote.
-- A trip with no quote (0 or NULL) can always be completed.
UPDATE trip
SET status = 'COMPLETED', updated_at = NOW()
WHERE id = $1 AND isactive = TRUE
  AND (COALESCE(total_quote, 0) = 0 OR COALESCE(paid_amount, 0) >= total_quote)
RETURNING *;


-- name: UpdateTripExpense :one
-- Edits one expense entry by its id. A NULL value keeps the saved one.
UPDATE trip_expenses
SET
    expenses_id = COALESCE(sqlc.narg('expenses_id'), expenses_id),
    cost = COALESCE(sqlc.narg('cost'), cost),
    receipt_url = COALESCE(sqlc.narg('receipt_url'), receipt_url),
    remark = COALESCE(sqlc.narg('remark'), remark),
    transaction_date = COALESCE(sqlc.narg('transaction_date'), transaction_date),
    updated_at = NOW()
WHERE id = sqlc.arg('id')
RETURNING *;

 

-- ===== Fuel log =====

-- name: CreateFuelLog :one
INSERT INTO fuel_logs (car_id, trip_id, driver_id, amount, liters, fuel_date, receipt_url, notes, created_by)
VALUES (
    sqlc.arg('car_id'), sqlc.narg('trip_id'), sqlc.narg('driver_id'), sqlc.arg('amount'),
    sqlc.narg('liters'), sqlc.arg('fuel_date'), sqlc.narg('receipt_url'), sqlc.narg('notes'),
    sqlc.narg('created_by')
)
RETURNING *;

-- name: GetFuelLog :one
SELECT * FROM fuel_logs WHERE id = $1;

-- name: ListFuelLogs :many
-- Every filter is optional; a NULL filter matches everything.
SELECT * FROM fuel_logs
WHERE (sqlc.narg('car_id')::int IS NULL OR car_id = sqlc.narg('car_id'))
  AND (sqlc.narg('trip_id')::int IS NULL OR trip_id = sqlc.narg('trip_id'))
  AND (sqlc.narg('driver_id')::int IS NULL OR driver_id = sqlc.narg('driver_id'))
  AND (sqlc.narg('from_date')::date IS NULL OR fuel_date >= sqlc.narg('from_date'))
  AND (sqlc.narg('to_date')::date IS NULL OR fuel_date <= sqlc.narg('to_date'))
ORDER BY fuel_date DESC, id DESC;

-- name: UpdateFuelLog :one
-- A NULL value keeps the saved one. Car, trip and driver stay as logged.
UPDATE fuel_logs
SET
    amount      = COALESCE(sqlc.narg('amount'), amount),
    liters      = COALESCE(sqlc.narg('liters'), liters),
    fuel_date   = COALESCE(sqlc.narg('fuel_date'), fuel_date),
    receipt_url = COALESCE(sqlc.narg('receipt_url'), receipt_url),
    notes       = COALESCE(sqlc.narg('notes'), notes),
    updated_at  = NOW()
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: DeleteFuelLog :execrows
DELETE FROM fuel_logs WHERE id = $1;

-- ===== Cost history =====

-- name: ListCosts :many
-- One history of fuel, trip and driver costs, newest first. Each row says where
-- it comes from (source + source_id). This only lists records. A trip's total
-- cost is its fuel + trip expenses (see GetTripDetail).
-- car_id matches fuel rows and trip rows (through the trip's car). Driver pay
-- is not tied to a car. Old finished trips may have no car.
-- Rows saved without a date use the time they were recorded.
SELECT * FROM (
    SELECT
        'trip'::text AS cost_type,
        'trip_expense'::text AS source,
        te.id AS source_id,
        COALESCE(te.transaction_date::timestamp, te.updated_at) AS cost_date,
        te.cost::numeric AS amount,
        t.id AS trip_id,
        t.driver_id AS driver_id,
        t.car_id AS car_id,
        e.name::text AS description,
        te.remark AS notes,
        te.receipt_url AS receipt_url
    FROM trip_expenses te
    JOIN expenses e ON e.id = te.expenses_id
    -- LEFT JOIN only so sqlc types trip_id/driver_id as nullable; every expense has a trip.
    LEFT JOIN trip t ON t.id = te.trip_id

    UNION ALL
    SELECT
        'driver', 'driver_ledger', dl.id, dl.created_at, dl.amount,
        dl.related_trip_id, dl.driver_id, NULL::int, dl.entry_type::text, dl.notes, NULL::text
    FROM driver_ledger dl

    UNION ALL
    SELECT
        'fuel', 'fuel_log', f.id, f.fuel_date::timestamp, f.amount,
        f.trip_id, f.driver_id, f.car_id,
        ('Fuel' || COALESCE(' ' || f.liters::text || ' L', ''))::text, f.notes, f.receipt_url
    FROM fuel_logs f
) c
WHERE (sqlc.narg('cost_type')::text IS NULL OR c.cost_type = sqlc.narg('cost_type'))
  AND (sqlc.narg('trip_id')::int IS NULL OR c.trip_id = sqlc.narg('trip_id'))
  AND (sqlc.narg('driver_id')::int IS NULL OR c.driver_id = sqlc.narg('driver_id'))
  AND (sqlc.narg('car_id')::int IS NULL OR c.car_id = sqlc.narg('car_id'))
  AND (sqlc.narg('from_date')::date IS NULL OR c.cost_date >= sqlc.narg('from_date')::date)
  AND (sqlc.narg('to_date')::date IS NULL OR c.cost_date < sqlc.narg('to_date')::date + 1)
ORDER BY c.cost_date DESC NULLS LAST, c.source, c.source_id DESC;

-- ===== Finance ledgers (migration 00024) =====

-- name: AddTripCashEntry :one
-- Records allowance given to, or money returned by, the driver, and moves the
-- trip's running total by the same amount in this one statement. No row comes
-- back if the trip is missing or deleted, or the total would go below 0.
WITH bumped AS (
    UPDATE trip
    SET driver_allowance = driver_allowance
            + CASE WHEN sqlc.arg('entry_type')::trip_cash_type = 'ALLOWANCE' THEN sqlc.arg('amount')::numeric ELSE 0 END,
        returned_amount = COALESCE(returned_amount, 0)
            + CASE WHEN sqlc.arg('entry_type')::trip_cash_type = 'RETURN' THEN sqlc.arg('amount')::numeric ELSE 0 END,
        updated_at = NOW()
    WHERE trip.id = sqlc.arg('trip_id') AND trip.isactive = TRUE
      AND driver_allowance
            + CASE WHEN sqlc.arg('entry_type')::trip_cash_type = 'ALLOWANCE' THEN sqlc.arg('amount')::numeric ELSE 0 END >= 0
      AND COALESCE(returned_amount, 0)
            + CASE WHEN sqlc.arg('entry_type')::trip_cash_type = 'RETURN' THEN sqlc.arg('amount')::numeric ELSE 0 END >= 0
    RETURNING trip.id
)
INSERT INTO trip_cash_entries (trip_id, entry_type, amount, notes, created_by, created_by_name)
SELECT bumped.id, sqlc.arg('entry_type')::trip_cash_type, sqlc.arg('amount')::numeric, sqlc.narg('notes'),
       sqlc.narg('created_by')::uuid,
       (SELECT u.first_name || ' ' || u.last_name FROM users u WHERE u.id = sqlc.narg('created_by')::uuid)
FROM bumped
RETURNING *;

-- name: ListTripCashEntries :many
SELECT * FROM trip_cash_entries
WHERE trip_id = $1
ORDER BY created_at, id;

-- name: GetTripCashTotalsForUpdate :one
-- Locks the trip row until the transaction ends, so two edits can't both read
-- the old total.
SELECT id, driver_allowance, COALESCE(returned_amount, 0)::float8 AS returned_amount, isactive
FROM trip
WHERE id = $1
FOR UPDATE;

-- name: GetTripExpenseForUpdate :one
SELECT * FROM trip_expenses WHERE id = $1 FOR UPDATE;

-- name: GetFuelLogForUpdate :one
SELECT * FROM fuel_logs WHERE id = $1 FOR UPDATE;

-- name: AddFinanceAudit :exec
-- old_data/new_data are the row as JSON before and after; NULL for a create's
-- old_data and a delete's new_data.
INSERT INTO finance_audit_log (entity_type, entity_id, trip_id, action, old_data, new_data, changed_by, changed_by_name)
VALUES (
    sqlc.arg('entity_type'), sqlc.arg('entity_id'), sqlc.narg('trip_id'), sqlc.arg('action'),
    sqlc.narg('old_data'), sqlc.narg('new_data'), sqlc.narg('changed_by')::uuid,
    (SELECT u.first_name || ' ' || u.last_name FROM users u WHERE u.id = sqlc.narg('changed_by')::uuid)
);

-- name: ListFinanceAudit :many
-- Newest first. Every filter is optional; a NULL filter matches everything.
SELECT * FROM finance_audit_log
WHERE (sqlc.narg('entity_type')::text IS NULL OR entity_type = sqlc.narg('entity_type'))
  AND (sqlc.narg('entity_id')::int IS NULL OR entity_id = sqlc.narg('entity_id'))
  AND (sqlc.narg('trip_id')::int IS NULL OR trip_id = sqlc.narg('trip_id'))
ORDER BY changed_at DESC, id DESC;
