-- T95: indexes from the speed work in PR #70 (T61) that never reached main.
-- Indexes only; no data changes. IF NOT EXISTS, so a database that already
-- has them (a test copy that ran #70's branch) upgrades without error.
--
-- Bookings by status: today's arrivals ("confirmed"), guests in the hotel
-- ("checked_in"), online holds, what in-house guests owe. Without it each of
-- these reads every booking the hotel ever had.
CREATE INDEX IF NOT EXISTS bookings_status ON bookings (status, check_in);
-- Stays that overlap some dates ("check_in < ? AND check_out > ?"): the
-- bookings list, reports, the calendar. Old stays ended long ago, so
-- starting from the end date reads only recent bookings.
CREATE INDEX IF NOT EXISTS bookings_check_out ON bookings (check_out, check_in);
-- A guest's stays by status and date: the guest list's stays and last stay.
CREATE INDEX IF NOT EXISTS bookings_guest_stay ON bookings (guest_id, status, check_in);
-- When guests actually checked in and out: "checked in today", "left
-- today" (the front desk's Today) and bills of guests who left owing. On a
-- hotel with 120,000 old stays these read every booking without an index.
-- Status first, so SQLite picks these over bookings_status even before it
-- has statistics.
CREATE INDEX IF NOT EXISTS bookings_checked_in_at ON bookings (status, checked_in_at);
CREATE INDEX IF NOT EXISTS bookings_checked_out_at ON bookings (status, checked_out_at);
