-- What a source says about the number of rooms (T85). Shown as "reported",
-- never as rooms that can be booked.
ALTER TABLE hotels ADD COLUMN reported_rooms INTEGER NOT NULL DEFAULT 0;
-- Why a hotel waits for a person, worked out by Ready. '' = not looked at, or
-- nothing in the way.
ALTER TABLE hotels ADD COLUMN waits TEXT NOT NULL DEFAULT '';
CREATE INDEX hotels_waits ON hotels (waits) WHERE waits != '';
