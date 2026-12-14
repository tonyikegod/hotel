-- Cancellation rule (T64): cancel at least cancel_free_hours before arrival
-- (check-in time on the arrival day) and nothing is kept; later, or a
-- no-show, and the hotel keeps everything paid ('paid') or one night
-- ('first_night'), never more than was paid.
ALTER TABLE hotel_profile ADD COLUMN cancel_free_hours INTEGER NOT NULL DEFAULT 24;
ALTER TABLE hotel_profile ADD COLUMN cancel_keep TEXT NOT NULL DEFAULT 'paid';
-- What the hotel kept from a cancelled or no-show booking, fixed when it
-- was cancelled. Older cancellations kept nothing, as before.
ALTER TABLE bookings ADD COLUMN cancel_fee_kobo INTEGER NOT NULL DEFAULT 0;
