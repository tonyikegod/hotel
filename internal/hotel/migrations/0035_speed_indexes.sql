-- T61: speed for big hotels. Adds indexes only; no data changes.
-- A guest's stays by status and date, read without opening the bookings
-- themselves: the guest list's "stays" and "last stay" (Guests screen,
-- guest search).
CREATE INDEX IF NOT EXISTS bookings_guest_stay ON bookings (guest_id, status, check_in);
-- Stays that overlap some dates ("check_in < ? AND check_out > ?"): Reports,
-- the calendar, availability, the room board. Old stays end long ago, so
-- starting from the end date reads only recent bookings instead of every
-- booking since the hotel opened (11 ms → under 1 ms for a month on the big
-- test hotel).
CREATE INDEX IF NOT EXISTS bookings_check_out ON bookings (check_out, check_in);
-- Bookings by status: today's arrivals ("confirmed"), guests in the hotel
-- ("checked_in"), online holds. These are a few dozen rows; without this
-- index the hotel read every booking it ever had (Today, 27 ms → under 1 ms
-- on the big test hotel).
CREATE INDEX IF NOT EXISTS bookings_status ON bookings (status, check_in);
