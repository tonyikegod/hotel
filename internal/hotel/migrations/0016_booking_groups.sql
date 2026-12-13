-- Group and multi-room bookings (T11). A group is several bookings made
-- together (a wedding party, a company, a team) with one contact and one
-- combined bill. Each room keeps its own booking and bill lines, so reports,
-- invoices and the rest work as before.
CREATE TABLE booking_groups (
  id            INTEGER PRIMARY KEY,
  ref           TEXT    NOT NULL UNIQUE,      -- GR-XXXXXX
  name          TEXT    NOT NULL,
  company       TEXT    NOT NULL DEFAULT '',
  contact_name  TEXT    NOT NULL DEFAULT '',
  contact_phone TEXT    NOT NULL DEFAULT '',
  contact_email TEXT    NOT NULL DEFAULT '',
  notes         TEXT    NOT NULL DEFAULT '',
  guest_id      INTEGER REFERENCES guests(id), -- the contact's guest record: rooms booked under the contact
  created_at    TEXT    NOT NULL,
  updated_at    TEXT    NOT NULL
);

ALTER TABLE bookings ADD COLUMN group_id INTEGER REFERENCES booking_groups(id);
CREATE INDEX bookings_group ON bookings (group_id) WHERE group_id IS NOT NULL;
