-- Every change to a stay's dates, room or room charge, kept for good.
-- The booking holds the current values (so occupancy, revenue and room taxes
-- stay right); this table is the history shown on the bill.
CREATE TABLE stay_changes (
  id              INTEGER PRIMARY KEY,
  booking_id      INTEGER NOT NULL REFERENCES bookings(id),
  old_room_id     INTEGER NOT NULL,
  new_room_id     INTEGER NOT NULL,
  old_check_in    TEXT    NOT NULL,
  old_check_out   TEXT    NOT NULL,
  new_check_in    TEXT    NOT NULL,
  new_check_out   TEXT    NOT NULL,
  old_total_kobo  INTEGER NOT NULL,
  new_total_kobo  INTEGER NOT NULL,
  pricing         TEXT    NOT NULL,   -- keep | list | rate
  reason          TEXT    NOT NULL DEFAULT '',
  staff_id        INTEGER NOT NULL DEFAULT 0,
  staff_name      TEXT    NOT NULL DEFAULT '',
  created_at      TEXT    NOT NULL
);
CREATE INDEX stay_changes_booking ON stay_changes (booking_id);
