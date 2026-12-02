-- A driver can be the current driver of at most one car.
-- Before running, check for duplicates (must return no rows):
--   SELECT current_driver_id, count(*) FROM cars
--   WHERE current_driver_id IS NOT NULL GROUP BY 1 HAVING count(*) > 1;

-- +goose Up
CREATE UNIQUE INDEX cars_one_car_per_driver
ON cars (current_driver_id) WHERE current_driver_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS cars_one_car_per_driver;
