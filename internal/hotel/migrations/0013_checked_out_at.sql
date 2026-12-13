-- When the guest actually checked out (UTC). The tax report counts a bill in
-- the period it was closed. Stays checked out before this migration have no
-- time; reports fall back to their check-out date.
ALTER TABLE bookings ADD COLUMN checked_out_at TEXT NOT NULL DEFAULT '';
