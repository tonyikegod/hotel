-- A guest's private link can end, and a replaced one stays dead (T197).
--
-- days: the link stops working this many days after check-out; 0, which every
-- link made before this has, is never. until: a later day a guest was given
-- after showing again who they are. replaced_at: the hotel replaced the link
-- because it went to the wrong person, so no page may show the new one: it
-- only goes to the phone or email on the booking.
ALTER TABLE receipts ADD COLUMN days        INTEGER NOT NULL DEFAULT 0;
ALTER TABLE receipts ADD COLUMN until       TEXT    NOT NULL DEFAULT '';
ALTER TABLE receipts ADD COLUMN replaced_at TEXT    NOT NULL DEFAULT '';
