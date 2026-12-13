-- Guest registration (police / immigration register).
-- Identity lives on the guest; details of this particular stay on the booking.
ALTER TABLE guests ADD COLUMN id_type     TEXT NOT NULL DEFAULT '';
ALTER TABLE guests ADD COLUMN id_number   TEXT NOT NULL DEFAULT '';
ALTER TABLE guests ADD COLUMN nationality TEXT NOT NULL DEFAULT '';
ALTER TABLE guests ADD COLUMN address     TEXT NOT NULL DEFAULT '';
ALTER TABLE guests ADD COLUMN company     TEXT NOT NULL DEFAULT '';

ALTER TABLE bookings ADD COLUMN purpose       TEXT    NOT NULL DEFAULT '';
ALTER TABLE bookings ADD COLUMN arriving_from TEXT    NOT NULL DEFAULT '';
ALTER TABLE bookings ADD COLUMN going_to      TEXT    NOT NULL DEFAULT '';
ALTER TABLE bookings ADD COLUMN vehicle_plate TEXT    NOT NULL DEFAULT '';
ALTER TABLE bookings ADD COLUMN adults        INTEGER NOT NULL DEFAULT 1;
ALTER TABLE bookings ADD COLUMN children      INTEGER NOT NULL DEFAULT 0;
-- When the guest was actually checked in (UTC). Empty for older bookings.
ALTER TABLE bookings ADD COLUMN checked_in_at TEXT    NOT NULL DEFAULT '';

CREATE INDEX bookings_check_in ON bookings (check_in);
