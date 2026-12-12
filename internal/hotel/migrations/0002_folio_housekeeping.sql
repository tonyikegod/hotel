-- Housekeeping state of each room. clean | dirty | inspected | out_of_order
ALTER TABLE rooms ADD COLUMN hk_status TEXT NOT NULL DEFAULT 'clean';
ALTER TABLE rooms ADD COLUMN hk_note   TEXT NOT NULL DEFAULT '';

-- Guest bill (folio). The room charge is bookings.total_kobo; these lines add
-- extras, discounts, payments and refunds. Lines are never deleted, only voided.
CREATE TABLE folio_lines (
  id          INTEGER PRIMARY KEY,
  booking_id  INTEGER NOT NULL REFERENCES bookings(id),
  kind        TEXT    NOT NULL CHECK (kind IN ('charge','discount','payment','refund')),
  description TEXT    NOT NULL,
  amount_kobo INTEGER NOT NULL CHECK (amount_kobo > 0),
  method      TEXT    NOT NULL DEFAULT '',   -- payments: cash, pos, transfer, paystack
  reference   TEXT    NOT NULL DEFAULT '',
  staff_id    INTEGER NOT NULL DEFAULT 0,
  staff_name  TEXT    NOT NULL DEFAULT '',
  voided      INTEGER NOT NULL DEFAULT 0,
  void_reason TEXT    NOT NULL DEFAULT '',
  created_at  TEXT    NOT NULL,
  updated_at  TEXT    NOT NULL
);
CREATE INDEX folio_lines_booking ON folio_lines (booking_id);
CREATE INDEX folio_lines_created ON folio_lines (created_at);

-- Who did what. Replicated so owners can review it remotely.
CREATE TABLE audit_log (
  id         INTEGER PRIMARY KEY,
  staff_id   INTEGER NOT NULL DEFAULT 0,
  staff_name TEXT    NOT NULL DEFAULT '',
  action     TEXT    NOT NULL,
  subject    TEXT    NOT NULL DEFAULT '',
  details    TEXT    NOT NULL DEFAULT '',
  created_at TEXT    NOT NULL
);
CREATE INDEX audit_log_created ON audit_log (created_at);

ALTER TABLE staff ADD COLUMN full_name TEXT NOT NULL DEFAULT '';
