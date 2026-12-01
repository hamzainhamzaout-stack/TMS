-- +goose Up
ALTER TYPE trip_status RENAME TO trip_status_old;
CREATE TYPE trip_status AS ENUM ('PLANNED', 'IN_TRANSIT', 'DELIVERED', 'COMPLETED', 'CANCELLED');

ALTER TABLE trip ALTER COLUMN status DROP DEFAULT;
ALTER TABLE trip ALTER COLUMN status TYPE trip_status USING (
    CASE
        WHEN status::text = 'CONFIRMED' THEN 'IN_TRANSIT'
        ELSE status::text
    END
)::trip_status;
ALTER TABLE trip ALTER COLUMN status SET DEFAULT 'PLANNED';

DROP TYPE trip_status_old;

-- +goose Down
ALTER TYPE trip_status RENAME TO trip_status_new;
CREATE TYPE trip_status AS ENUM ('PLANNED', 'CONFIRMED', 'COMPLETED', 'CANCELLED');

ALTER TABLE trip ALTER COLUMN status DROP DEFAULT;
ALTER TABLE trip ALTER COLUMN status TYPE trip_status USING (
    CASE
        WHEN status::text IN ('IN_TRANSIT', 'DELIVERED') THEN 'CONFIRMED'
        ELSE status::text
    END
)::trip_status;
ALTER TABLE trip ALTER COLUMN status SET DEFAULT 'PLANNED';

DROP TYPE trip_status_new;
