-- T102: a guest who is at the hotel while their room is still being
-- cleaned. UTC; empty until the desk records it. Their booking stays
-- "confirmed" until they are checked in, so nothing counts them as in the
-- room early. Replicated with the booking.
ALTER TABLE bookings ADD COLUMN arrived_at TEXT NOT NULL DEFAULT '';
