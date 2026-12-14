-- What guests see about each room type on the booking page (T63): the bed
-- size (single, double, queen, king, twin; empty when not said) and its
-- features as codes, for example "ac,wifi,tv" (see roomdetails.go).
ALTER TABLE room_types ADD COLUMN bed TEXT NOT NULL DEFAULT '';
ALTER TABLE room_types ADD COLUMN features TEXT NOT NULL DEFAULT '';
