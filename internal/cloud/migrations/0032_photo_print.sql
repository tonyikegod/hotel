-- A fingerprint of each hotel photo (T123), so the same picture can't be
-- added to a hotel twice. 0 is "not worked out yet": photos saved before
-- this get theirs from their small file the next time the hotel adds one.
ALTER TABLE photos ADD COLUMN print INTEGER NOT NULL DEFAULT 0;
