-- Guest profiles: notes, a phone key for spotting returning guests whatever
-- way the number was typed (0803…, +234 803…), and merging of duplicates.
-- A merged guest is kept (merged_into = the guest it now belongs to), never
-- deleted, so history and the VPS copy stay whole.
ALTER TABLE guests ADD COLUMN notes       TEXT    NOT NULL DEFAULT '';
ALTER TABLE guests ADD COLUMN phone_key   TEXT    NOT NULL DEFAULT '';
ALTER TABLE guests ADD COLUMN merged_into INTEGER NOT NULL DEFAULT 0;

-- Last 10 digits of the phone number (same rule as phoneKey in Go).
UPDATE guests SET phone_key = substr(replace(replace(replace(replace(replace(replace(phone,
  '+', ''), ' ', ''), '-', ''), '(', ''), ')', ''), '.', ''), -10) WHERE phone != '';

CREATE INDEX guests_phone_key ON guests (phone_key);
CREATE INDEX bookings_guest ON bookings (guest_id);
