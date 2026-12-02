-- +goose Up

-- The car used on a trip. Set automatically from the driver's current car when
-- the trip is created, so trip costs can be filtered by car.
ALTER TABLE trip ADD COLUMN car_id INTEGER REFERENCES cars (id) ON DELETE SET NULL;
CREATE INDEX idx_trip_car_id ON trip (car_id);

-- Fill in open trips only: their driver's current car is the car in use.
-- For finished trips we cannot know which car was used, so they stay empty.
UPDATE trip t
SET car_id = c.id
FROM cars c
WHERE c.current_driver_id = t.driver_id
  AND t.isactive = TRUE
  AND t.status IN ('PLANNED', 'IN_TRANSIT');

-- +goose Down
DROP INDEX IF EXISTS idx_trip_car_id;
ALTER TABLE trip DROP COLUMN IF EXISTS car_id;
