-- Moving to another room from a date, on one booking and one bill (T64, T176).
--
-- Which room a stay has on which nights. A stay that never moves has no rows
-- here, so nothing changes for those. A stay that moves has rows for all of
-- its nights, one after the other. bookings.room_id stays the room the guest
-- is in now, or will arrive in. Rows are never deleted: a changed plan marks
-- the old ones as dropped, so the copy on the VPS follows.
CREATE TABLE booking_rooms (
  id         INTEGER PRIMARY KEY,
  booking_id INTEGER NOT NULL REFERENCES bookings(id),
  room_id    INTEGER NOT NULL REFERENCES rooms(id),
  from_date  TEXT    NOT NULL,           -- the first night
  to_date    TEXT    NOT NULL,           -- the day of leaving this room
  dropped    INTEGER NOT NULL DEFAULT 0,
  created_at TEXT    NOT NULL,
  updated_at TEXT    NOT NULL,
  CHECK (from_date < to_date)
);
CREATE INDEX booking_rooms_booking ON booking_rooms (booking_id) WHERE dropped = 0;
CREATE INDEX booking_rooms_room ON booking_rooms (room_id, to_date) WHERE dropped = 0;

-- From which night a change of room holds ('' = the whole stay).
ALTER TABLE stay_changes ADD COLUMN from_date TEXT NOT NULL DEFAULT '';

-- Every stay's rooms and nights, whether it moves or not: what availability,
-- the calendar and room figures read. A guest who is in counts as checked in
-- only in the room they are in now; their other nights are booked.
CREATE VIEW stay_rooms AS
  SELECT b.id, b.ref, b.room_id, b.guest_id, b.check_in, b.check_out, b.status, b.hold_expires_at, b.source, b.total_kobo,
         b.check_in AS stay_in, b.check_out AS stay_out
    FROM bookings b
   WHERE NOT EXISTS (SELECT 1 FROM booking_rooms m WHERE m.booking_id = b.id AND m.dropped = 0)
  UNION ALL
  SELECT b.id, b.ref, m.room_id, b.guest_id, m.from_date, m.to_date,
         CASE WHEN b.status = 'checked_in' AND m.room_id <> b.room_id THEN 'confirmed' ELSE b.status END,
         b.hold_expires_at, b.source, b.total_kobo, b.check_in, b.check_out
    FROM booking_rooms m JOIN bookings b ON b.id = m.booking_id
   WHERE m.dropped = 0;
