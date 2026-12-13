ALTER TABLE rooms ADD COLUMN dnd INTEGER NOT NULL DEFAULT 0;
CREATE TABLE room_notes(id INTEGER PRIMARY KEY, room_id INTEGER NOT NULL REFERENCES rooms(id), note TEXT NOT NULL, author TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE INDEX notes_per_room ON room_notes(room_id,id);
-- booking_id is empty for a visitor's car; visitor then holds their name.
CREATE TABLE parking(id INTEGER PRIMARY KEY, plate TEXT NOT NULL, vehicle TEXT NOT NULL, booking_id INTEGER REFERENCES bookings(id), visitor TEXT NOT NULL DEFAULT '', logged_by TEXT NOT NULL,created_at TEXT NOT NULL);
CREATE INDEX parking_plate ON parking(plate);
CREATE TABLE parking_exits(id INTEGER PRIMARY KEY, parking_id INTEGER NOT NULL UNIQUE REFERENCES parking(id), logged_by TEXT NOT NULL, created_at TEXT NOT NULL);
